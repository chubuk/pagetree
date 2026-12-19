package pagetree

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// seoCacheTTL — страховка на случай правок контента мимо API (например,
// по ssh): кеш sitemap/llms перестраивается не реже раза в час. Основной
// путь обновления — инвалидация при записи (Store.SetOnChange).
const seoCacheTTL = time.Hour

// invalidateSEO сбрасывает SEO-кеш (вызывается Store.onChange после мутаций).
func (e *Engine) invalidateSEO() {
	e.seoMu.Lock()
	e.seoSitemap = nil
	e.seoLlms = nil
	e.seoAt = time.Time{}
	e.seoMu.Unlock()
}

// cachedSEO возвращает байты sitemap.xml и llms.txt, перестраивая кеш
// по инвалидации или TTL. Мьютекс держится на время rebuild — как cachedMenu.
func (e *Engine) cachedSEO() ([]byte, []byte, error) {
	e.seoMu.Lock()
	defer e.seoMu.Unlock()
	if e.seoSitemap != nil && time.Since(e.seoAt) < seoCacheTTL {
		return e.seoSitemap, e.seoLlms, nil
	}
	sm, ll, err := e.buildSEO()
	if err != nil {
		return nil, nil, err
	}
	e.seoSitemap, e.seoLlms, e.seoAt = sm, ll, time.Now()
	return sm, ll, nil
}

type sitemapURL struct {
	Loc     string  `xml:"loc"`
	Lastmod *string `xml:"lastmod,omitempty"`
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

// seoEntry — плоская запись для sitemap/llms.
type seoEntry struct {
	Title       string
	URL         string // root-relative, "/pages/about"
	Description string
	Modified    string // "" → без lastmod
}

// collectSEO разворачивает дерево ListTree в плоский список страниц/новостей:
// dir-записи (листинги) и orphan (json без md) пропускаются, их дети — берутся.
func (e *Engine) collectSEO(subdir string, into *[]seoEntry) error {
	tree, err := e.store.ListTree(subdir)
	if err != nil {
		return err
	}
	var walk func(entries []ContentEntry)
	walk = func(entries []ContentEntry) {
		for _, en := range entries {
			if en.Type == "dir" {
				walk(en.Children)
				continue
			}
			if en.Type != "page" && en.Type != "news" {
				continue // orphan: md нет, URL пустой
			}
			p, err := e.store.ReadPage(en.Path)
			if err != nil {
				continue // файл исчез между листингом и чтением — не падаем
			}
			if p.Meta.Draft || strings.Contains(p.Meta.SEO.Robots, "noindex") {
				continue
			}
			// Канонический URL главной: pathToURL даёт "/pages/", но сервер
			// отвечает на "/" (301 /pages/ → /) — в sitemap отдаём канон.
			u := en.URL
			if u == "/pages/" {
				u = "/"
			}
			*into = append(*into, seoEntry{
				Title:       p.Meta.Title,
				URL:         u,
				Description: p.Meta.SEO.MetaDescription,
				Modified:    p.Meta.Modified,
			})
		}
	}
	walk(tree)
	return nil
}

// absoluteURL раскрывает root-relative URL в абсолютный с percent-энкодингом
// пути (кириллица, пробелы, & в именах файлов); XML-escape делает xml.Marshal.
func (e *Engine) absoluteURL(rel string) string {
	u := url.URL{Path: rel}
	return strings.TrimRight(e.cfg.SiteURL, "/") + u.EscapedPath()
}

func (e *Engine) buildSEO() ([]byte, []byte, error) {
	var entries []seoEntry
	if err := e.collectSEO("pages", &entries); err != nil {
		return nil, nil, err
	}
	if err := e.collectSEO("news", &entries); err != nil {
		return nil, nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].URL < entries[j].URL })

	// --- sitemap.xml ---
	set := sitemapURLSet{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	for _, en := range entries {
		sm := sitemapURL{Loc: e.absoluteURL(en.URL)}
		if en.Modified != "" {
			d := en.Modified
			sm.Lastmod = &d
		}
		set.URLs = append(set.URLs, sm)
	}
	sitemapXML, err := xml.MarshalIndent(set, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	sitemap := append([]byte(xml.Header), sitemapXML...)

	// --- llms.txt (v2: H1 + blockquote + секции ссылок) ---
	var b strings.Builder
	b.WriteString("# " + e.siteName() + "\n\n")
	b.WriteString("> Markdown-оглавление сайта " + strings.TrimRight(e.cfg.SiteURL, "/") +
		" для ИИ-агентов.\n\n")
	for _, section := range []struct{ title, kind string }{{"Страницы", "page"}, {"Новости", "news"}} {
		b.WriteString("## " + section.title + "\n\n")
		for _, en := range entries {
			if en.Title == "" || en.URL == "/" {
				continue // главная — не элемент оглавления
			}
			isNews := strings.HasPrefix(en.URL, "/news/")
			if isNews != (section.kind == "news") {
				continue
			}
			b.WriteString("- [" + en.Title + "](" + e.absoluteURL(en.URL) + ")")
			if en.Description != "" {
				b.WriteString(": " + en.Description)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return sitemap, []byte(b.String()), nil
}

const defaultRobotsTpl = `User-agent: *
Disallow: /api/
Disallow: /admin
Disallow: /content/admin/
Disallow: /mcp/
Disallow: /install
Disallow: /uninstall
Disallow: /autologin

Sitemap: %s/sitemap.xml
`

func (e *Engine) defaultRobots() []byte {
	return []byte(strings.ReplaceAll(defaultRobotsTpl, "%s", strings.TrimRight(e.cfg.SiteURL, "/")))
}

// --- SEO-файлы DataDir (override): robots.txt, llms.txt ---

// seoFileNames — жёсткий allowlist: через API пишутся только эти файлы.
var seoFileNames = map[string]bool{"robots.txt": true, "llms.txt": true}

func validSEOFile(name string) bool { return seoFileNames[name] }

// seoFilePath возвращает абсолютный путь override-файла в DataDir.
func (e *Engine) seoFilePath(name string) (string, error) {
	if !validSEOFile(name) {
		return "", fmt.Errorf("имя %q не в allowlist (robots.txt, llms.txt)", name)
	}
	if e.cfg.DataDir == "" {
		return "", fmt.Errorf("DataDir не настроен: SEO-файлы недоступны")
	}
	return filepath.Join(e.cfg.DataDir, name), nil
}

// readSEOFile возвращает содержимое и источник: "file" (override в DataDir)
// или "default"/"generated" (встроенный дефолт robots / сгенерированный llms).
func (e *Engine) readSEOFile(name string) ([]byte, string, error) {
	p, err := e.seoFilePath(name)
	if err != nil {
		return nil, "", err
	}
	if fd, err := os.ReadFile(p); err == nil {
		return fd, "file", nil
	} else if !os.IsNotExist(err) {
		e.log.Warn("seo file unreadable, serving fallback", "file", name, "error", err)
	}
	if name == "robots.txt" {
		return e.defaultRobots(), "default", nil
	}
	// llms.txt — сгенерированное оглавление (из кеша)
	_, data, err := e.cachedSEO()
	if err != nil {
		return nil, "", err
	}
	return data, "generated", nil
}

// writeSEOFile сохраняет override-файл атомарно (0644, uid 1001-совместимо).
func (e *Engine) writeSEOFile(name string, content []byte) error {
	p, err := e.seoFilePath(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("mkdir DataDir: %w", err)
	}
	return atomicWrite(p, content, 0o644)
}

// deleteSEOFile удаляет override — файл возвращается к дефолту/генерации.
func (e *Engine) deleteSEOFile(name string) error {
	p, err := e.seoFilePath(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// --- HTTP handlers ---

func (e *Engine) sitemapHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		data, _, err := e.cachedSEO()
		if err != nil {
			e.log.Error("sitemap build failed", "error", err)
			http.Error(w, "sitemap недоступен", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write(data)
	})
}

func (e *Engine) llmsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		var data []byte
		if e.cfg.DataDir != "" {
			if fd, err := os.ReadFile(filepath.Join(e.cfg.DataDir, "llms.txt")); err == nil {
				data = fd // override-файл: читается с диска на каждый запрос, кеш не нужен
			} else if !os.IsNotExist(err) {
				e.log.Warn("llms.txt override unreadable, serving generated", "error", err)
			}
		}
		if data == nil {
			_, gen, err := e.cachedSEO()
			if err != nil {
				e.log.Error("llms.txt build failed", "error", err)
				http.Error(w, "llms.txt недоступен", http.StatusInternalServerError)
				return
			}
			data = gen
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write(data)
	})
}

func (e *Engine) robotsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		data := e.defaultRobots()
		if e.cfg.DataDir != "" {
			if fd, err := os.ReadFile(filepath.Join(e.cfg.DataDir, "robots.txt")); err == nil {
				data = fd
			} else if !os.IsNotExist(err) {
				// файл есть, но не читается (права/владелец) — дефолт + warn, не 500
				e.log.Warn("robots.txt unreadable, serving default", "error", err)
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write(data)
	})
}

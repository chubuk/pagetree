package pagetree

import (
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- Public handlers ---

// isHomeSlug reports whether a /pages-relative path points at the root index.
// All forms (/pages/index, /index/, /index.md, /index.md/) are normalised.
func isHomeSlug(rel string) bool {
	p := strings.Trim(rel, "/")
	p = strings.TrimSuffix(p, ".md")
	return p == "index"
}

// homeHandler renders content/pages/index.md as the site home ("/").
func (e *Engine) homeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		p, err := e.store.ReadPage("pages/index.md")
		if err != nil || p.Meta.Draft {
			e.serve404(w, r)
			return
		}
		hp := *p
		hp.URL = "/"
		b, err := e.renderPage(&hp)
		if err != nil {
			e.log.Error("render home", "error", err)
			e.serve500(w)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		cachePublic(w)
		_, _ = w.Write(b)
	})
}

// pageHandler serves GET /pages/{path...}
func (e *Engine) pageHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		rel := e.stripBase(r.URL.Path, "/pages")
		if strings.HasSuffix(rel, ".md") {
			e.servePageMarkdown(w, r, "pages/"+rel)
			return
		}
		if isHomeSlug(rel) {
			http.Redirect(w, r, e.cfg.BaseURL+"/", http.StatusMovedPermanently)
			return
		}
		if rel == "" {
			e.servePageListing(w, r, "pages")
			return
		}
		// Check if it's a media file request (about_media/photo.jpg)
		if isMediaPath(rel) {
			e.serveFile(w, r, rel)
			return
		}
		pagePath, err := e.store.resolveURL("/pages/" + rel)
		if err != nil {
			// Нет страницы — но каталог с страницами существует → листинг секции
			if tree, _ := e.store.ListTree("pages/" + rel); len(tree) > 0 {
				e.servePageListing(w, r, "pages/"+rel)
				return
			}
			e.serve404(w, r)
			return
		}
		p, err := e.store.ReadPage(pagePath)
		if err != nil {
			e.serve404(w, r)
			return
		}
		if p.Meta.Draft {
			e.serve404(w, r)
			return
		}
		html, err := e.renderPage(p)
		if err != nil {
			e.log.Error("render page", "path", p.Path, "error", err)
			http.Error(w, "внутренняя ошибка", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		cachePublic(w)
		_, _ = w.Write(html)
	})
}

// newsHandler serves GET /news/{...} — blog, sections, news pages.
func (e *Engine) newsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		rel := e.stripBase(r.URL.Path, "/news")
		// rel = "", "releases/", "releases/v1.2"
		rel = strings.Trim(rel, "/")
		if strings.HasSuffix(rel, ".md") {
			e.servePageMarkdown(w, r, "news/"+rel)
			return
		}

		if rel == "" {
			e.serveBlogListing(w, r)
			return
		}

		parts := strings.SplitN(rel, "/", 2)
		section := parts[0]

		// Check media path
		if isMediaPath(rel) {
			e.serveFile(w, r, rel)
			return
		}

		if len(parts) == 1 {
			// Section listing or page at section level
			// Try as page first
			pagePath, err := e.store.resolveURL("/news/" + rel)
			if err == nil {
				p, _ := e.store.ReadPage(pagePath)
				if p != nil && !p.Meta.Draft {
					html, err := e.renderPage(p)
					if err == nil {
						w.Header().Set("Content-Type", "text/html; charset=utf-8")
						cachePublic(w)
						_, _ = w.Write(html)
						return
					}
				}
			}
			e.serveSectionListing(w, r, section)
			return
		}

		// section/slug — news page
		pagePath, err := e.store.resolveURL("/news/" + rel)
		if err != nil {
			e.serve404(w, r)
			return
		}
		p, err := e.store.ReadPage(pagePath)
		if err != nil {
			e.serve404(w, r)
			return
		}
		if p.Meta.Draft {
			e.serve404(w, r)
			return
		}
		html, err := e.renderPage(p)
		if err != nil {
			http.Error(w, "внутренняя ошибка", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		cachePublic(w)
		_, _ = w.Write(html)
	})
}

// servePageMarkdown отдаёт сырой markdown по .md-адресу (цель
// <link rel="alternate" type="text/markdown">). Draft → 404.
func (e *Engine) servePageMarkdown(w http.ResponseWriter, r *http.Request, rel string) {
	p, err := e.store.ReadPage(rel)
	if err != nil || p.Meta.Draft {
		e.serve404(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	cachePublic(w)
	_, _ = w.Write(p.Markdown)
}

// cachePublic — публичный контент (фрон) кэшируется коротко; админ-API всегда no-store.
func cachePublic(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "public, max-age=60")
}

// menuHandler serves GET /api/content/menu — JSON menu.
func (e *Engine) menuHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		menu := e.cachedMenu()
		w.Header().Set("Content-Type", "application/json")
		cachePublic(w)
		_ = json.NewEncoder(w).Encode(menu)
	})
}

// mediaHandler serves GET /media/{path...}
func (e *Engine) mediaHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		rel := e.stripBase(r.URL.Path, "/media")
		if rel == "" {
			http.NotFound(w, r)
			return
		}
		e.serveFile(w, r, "media/"+rel)
	})
}

// --- Helpers ---

// stripBase removes mount prefix from URL path.
func (e *Engine) stripBase(urlPath, prefix string) string {
	p := strings.TrimPrefix(urlPath, prefix)
	return strings.TrimPrefix(p, "/")
}

// isMediaPath checks if the path points to a media file (e.g., about_media/photo.jpg).
func isMediaPath(rel string) bool {
	return strings.Contains(rel, "_media/")
}

// serveFile serves a static file from content root.
func (e *Engine) serveFile(w http.ResponseWriter, r *http.Request, rel string) {
	clean, err := e.store.guard(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	abs := filepath.Join(e.store.root, filepath.FromSlash(clean))
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	// Content type
	ct := mime.TypeByExtension(filepath.Ext(abs))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, abs)
}

// servePageListing renders a paginated listing of pages.
func (e *Engine) servePageListing(w http.ResponseWriter, r *http.Request, root string) {
	page, perPage := queryPage(r), 10
	tree, _ := e.store.ListTree(root)
	var entries []ContentEntry
	collectPages(tree, &entries)
	entries = filterHome(entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Title < entries[j].Title })

	sec, _ := e.store.ReadSection(root)
	title := sec.Title
	if title == "" {
		title = "Страницы"
	}
	paged := pageSlice(entries, page, perPage)
	items := make([]ListItem, 0, len(paged))
	for _, it := range paged {
		items = append(items, ListItem{URL: it.URL, Title: it.Title})
	}
	e.serveListing(w, title, "/"+root, items, false, page, len(entries), perPage)
}

// serveBlogListing renders the blog feed (all news, date DESC).
func (e *Engine) serveBlogListing(w http.ResponseWriter, r *http.Request) {
	page, perPage := queryPage(r), 10
	all := e.collectDatedPages("news")
	paged := pageSlice(all, page, perPage)
	items := make([]ListItem, 0, len(paged))
	for _, n := range paged {
		items = append(items, ListItem{URL: n.URL, Title: n.Title, Date: n.Date})
	}
	e.serveListing(w, "Новости", "/news", items, true, page, len(all), perPage)
}

// serveSectionListing renders a section listing with pagination.
func (e *Engine) serveSectionListing(w http.ResponseWriter, r *http.Request, section string) {
	page, perPage := queryPage(r), 10
	all := e.collectDatedPages("news/" + section)

	sec, _ := e.store.ReadSection("news/" + section)
	title := sec.Title
	if title == "" {
		title = section
	}
	paged := pageSlice(all, page, perPage)
	items := make([]ListItem, 0, len(paged))
	for _, n := range paged {
		items = append(items, ListItem{URL: n.URL, Title: n.Title, Date: n.Date})
	}
	e.serveListing(w, title, "/news/"+section, items, false, page, len(all), perPage)
}

// datedPage — a page plus its meta date, for date-sorted listings.
type datedPage struct {
	ContentEntry
	Date string
}

// collectDatedPages flattens a subtree into non-draft pages sorted by date DESC.
// Uses the tree only (title/date/draft come from the sidecar already read by
// listDir) — no per-item markdown reads.
func (e *Engine) collectDatedPages(root string) []datedPage {
	tree, _ := e.store.ListTree(root)
	var entries []ContentEntry
	collectPages(tree, &entries)
	out := make([]datedPage, 0, len(entries))
	for _, item := range entries {
		if item.IsDraft {
			continue
		}
		out = append(out, datedPage{ContentEntry: item, Date: item.Date})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out
}

// serveListing renders any listing through the layouts/list theme layout.
func (e *Engine) serveListing(w http.ResponseWriter, title, crumbURL string, items []ListItem, isBlog bool, page, total, perPage int) {
	pages := (total + perPage - 1) / perPage
	if pages < 1 {
		pages = 1
	}
	data := e.buildPageData(&Page{URL: crumbURL, Meta: PageMeta{Title: title}})
	data.JSONLD = "" // listings are not articles
	data.Items = items
	data.IsBlog = isBlog
	data.Page = page
	data.Pages = pages
	for i := 1; i <= pages; i++ {
		data.Pagination = append(data.Pagination, PageLink{
			Num: i, URL: "?page=" + strconv.Itoa(i), Current: i == page,
		})
	}
	if page > 1 {
		data.PrevURL = "?page=" + strconv.Itoa(page-1)
	}
	if page < pages {
		data.NextURL = "?page=" + strconv.Itoa(page+1)
	}

	b, err := e.theme.render("layouts/list", data)
	if err != nil {
		e.log.Error("render listing", "title", title, "error", err)
		e.serve500(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	cachePublic(w)
	_, _ = w.Write(b)
}

// pageSlice returns the [page] window of items (1-based page).
func pageSlice[T any](items []T, page, perPage int) []T {
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > len(items) {
		start = len(items)
	}
	end := start + perPage
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}

// isSystemPage reports whether the page is a system one (home index or an
// error page 404/500/...): served at its own route, never listed or in the nav.
func isSystemPage(url string) bool {
	name := strings.TrimSuffix(path.Base(url), ".md")
	if name == "index" {
		return true
	}
	if len(name) != 3 {
		return false
	}
	for _, r := range name {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// filterHome drops system pages from public listings.
func filterHome(items []ContentEntry) []ContentEntry {
	out := items[:0]
	for _, it := range items {
		if it.URL == "/pages/index" || isSystemPage(it.URL) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// filterHomeMenu drops the root index page from the public nav.
func filterHomeMenu(items []menuItem) []menuItem {
	out := items[:0]
	for _, it := range items {
		if isSystemPage(it.URL) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// collectPages flattens ContentEntry tree to leaf pages.
func collectPages(entries []ContentEntry, out *[]ContentEntry) {
	for _, e := range entries {
		if e.Type == "page" || e.Type == "news" {
			*out = append(*out, e)
		}
		collectPages(e.Children, out)
	}
}

// queryPage extracts ?page=N.
func queryPage(r *http.Request) int {
	p, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || p < 1 {
		return 1
	}
	return p
}

// menuData — JSON structure for the menu endpoint.
type menuData struct {
	Pages []menuItem `json:"pages"`
	News  []menuItem `json:"news_sections"`

	// Nav rendering (computed): top-level items split to keep the header tidy.
	Visible []menuItem `json:"-"`
	More    []menuItem `json:"-"`
	HasNews bool       `json:"-"`
}

// menuMaxTop — max top-level nav items incl. the "Блог" link and "Ещё".
const menuMaxTop = 6

type menuItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Order int    `json:"order"`
	Count int    `json:"count,omitempty"`
}

// cachedMenu rebuilds the menu at most once per 15s (nav is on every page).
func (e *Engine) cachedMenu() menuData {
	e.menuMu.Lock()
	defer e.menuMu.Unlock()
	if time.Since(e.menuAt) < 15*time.Second {
		return e.menuData
	}
	e.menuData = e.buildMenu()
	e.menuAt = time.Now()
	return e.menuData
}

// buildMenu collects menu items from content.
func (e *Engine) buildMenu() menuData {
	var menu menuData

	// Pages with menu:true (the home index page is never listed — it is «Главная»)
	tree, _ := e.store.ListTree("pages")
	var pages []menuItem
	collectMenuItems(tree, e.store, &pages)
	pages = filterHomeMenu(pages)
	sort.Slice(pages, func(i, j int) bool {
		if pages[i].Order != pages[j].Order {
			return pages[i].Order < pages[j].Order
		}
		return pages[i].Title < pages[j].Title
	})
	if p, err := e.store.ReadPage("pages/index.md"); err == nil && !p.Meta.Draft {
		pages = append([]menuItem{{Title: "Главная", URL: "/"}}, pages...)
	}
	menu.Pages = pages

	// News sections
	newsTree, _ := e.store.ListTree("news")
	menu.HasNews = len(newsTree) > 0
	for _, entry := range newsTree {
		if entry.Type != "dir" {
			continue
		}
		sec, _ := e.store.ReadSection(entry.Path)
		if !sec.Menu {
			continue
		}
		var items []ContentEntry
		collectPages(entry.Children, &items)
		title := sec.MenuTitle
		if title == "" {
			title = sec.Title
		}
		if title == "" {
			title = entry.Title
		}
		menu.News = append(menu.News, menuItem{
			Title: title,
			URL:   entry.URL,
			Order: sec.Order,
			Count: len(items),
		})
	}
	sort.Slice(menu.News, func(i, j int) bool {
		if menu.News[i].Order != menu.News[j].Order {
			return menu.News[i].Order < menu.News[j].Order
		}
		return menu.News[i].Title < menu.News[j].Title
	})

	// Split page items so the header stays tidy: keep room for "Блог" and "Ещё".
	budget := menuMaxTop
	if menu.HasNews {
		budget-- // the blog link
	}
	if len(pages) <= budget {
		menu.Visible = pages
	} else {
		menu.Visible = pages[:budget-1] // reserve one slot for "Ещё"
		menu.More = pages[budget-1:]
	}
	return menu
}

// collectMenuItems picks pages with menu:true from tree.
func collectMenuItems(entries []ContentEntry, s *Store, out *[]menuItem) {
	for _, e := range entries {
		if e.Type == "page" || e.Type == "news" {
			p, err := s.ReadPage(e.Path)
			if err == nil && p.Meta.Menu {
				label := p.Meta.MenuTitle
				if label == "" {
					label = p.Meta.Title
				}
				*out = append(*out, menuItem{
					Title: label,
					URL:   p.URL,
					Order: p.Meta.Order,
				})
			}
		}
		collectMenuItems(e.Children, s, out)
	}
}

// serve404 renders the theme 404 layout (falls back to plain HTML).
func (e *Engine) serve404(w http.ResponseWriter, r *http.Request) {
	if e.errorPage(w, http.StatusNotFound) {
		return
	}
	data := e.buildPageData(&Page{URL: "/404", Meta: PageMeta{Title: "404 — Страница не найдена"}})
	data.JSONLD = ""
	data.Breadcrumbs = []Breadcrumb{{Name: "Главная", URL: "/"}}
	b, err := e.theme.render("layouts/404", data)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if err != nil {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta charset="utf-8"><title>404</title></head>` +
			`<body><h1>404 — Страница не найдена</h1></body></html>`))
		return
	}
	_, _ = w.Write(b)
}

// serve500 renders a 500 from the embedded default theme, so a broken on-disk
// theme cannot break the error page itself.
func (e *Engine) serve500(w http.ResponseWriter) {
	if e.errorPage(w, http.StatusInternalServerError) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write(renderEmbedded("layouts/500"))
}

// errorPage renders content/pages/<code>.md as the error page (noindex).
// Reports false when the file is missing or fails to render — the caller then
// falls back to its built-in page, so a broken 404.md cannot loop or panic.
func (e *Engine) errorPage(w http.ResponseWriter, code int) bool {
	p, err := e.store.ReadPage("pages/" + strconv.Itoa(code) + ".md")
	if err != nil {
		return false
	}
	hp := *p
	hp.URL = "/" + strconv.Itoa(code)
	hp.Meta.SEO.Robots = "noindex, nofollow"
	hp.Meta.Draft = false // a draft 404.md must still answer the error
	b, err := e.renderPage(&hp)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(b)
	return true
}

// themeAssetHandler serves GET /theme/assets/{path...} (CSS, images, fonts).
func (e *Engine) themeAssetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/theme/assets/")
		rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
		if rel == "" {
			http.NotFound(w, r)
			return
		}
		ext := strings.ToLower(path.Ext(rel))
		if !allowedThemeAsset[ext] {
			http.NotFound(w, r)
			return
		}
		b, err := e.theme.readAsset(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if ct := mime.TypeByExtension(ext); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Revalidate on every use so a theme edit is visible immediately, but
		// still 304-able via ETag (theme version = hash of all theme files).
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		w.Header().Set("ETag", `"`+e.theme.version()+`"`)
		if r.Header.Get("If-None-Match") == `"`+e.theme.version()+`"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(b)
	})
}

// allowedThemeAsset — extensions servable from content/theme/assets.
var allowedThemeAsset = map[string]bool{
	".css": true, ".js": true, ".svg": true, ".png": true, ".jpg": true, ".jpeg": true,
	".webp": true, ".gif": true, ".ico": true,
	".woff": true, ".woff2": true, ".ttf": true,
}

package pagetree

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ThemeAPI manages content/theme/ files. The consumer MUST wrap it with
// super-admin auth (theme templates are trusted HTML served to visitors).
//
//	GET  /files          — list editable theme files
//	GET  /file?path=     — read one file
//	PUT  /file           — {path, content}; validated before writing
//	POST /reset          — restore the embedded default theme
func (e *Engine) themeAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /files", e.themeFiles)
	mux.HandleFunc("GET /file", e.themeReadFile)
	mux.HandleFunc("PUT /file", e.themeWriteFile)
	mux.HandleFunc("POST /reset", e.themeReset)
	return mux
}

// themeEditableExt — file types editable through the theme API.
var themeEditableExt = map[string]bool{".html": true, ".css": true}

// themeFiles lists the files of the active theme source.
func (e *Engine) themeFiles(w http.ResponseWriter, r *http.Request) {
	files, err := e.theme.snapshot()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)

	type fileInfo struct {
		Path     string `json:"path"`
		Size     int    `json:"size"`
		Editable bool   `json:"editable"`
	}
	out := make([]fileInfo, 0, len(names))
	for _, n := range names {
		out = append(out, fileInfo{Path: n, Size: len(files[n]), Editable: themeEditableExt[path.Ext(n)]})
	}
	jsonOK(w, map[string]any{
		"files":   out,
		"on_disk": e.theme.onDisk(),
		"version": e.theme.version(),
	})
}

// themeReadFile returns a single theme file's content.
func (e *Engine) themeReadFile(w http.ResponseWriter, r *http.Request) {
	rel, ok := themeRelPath(r.URL.Query().Get("path"))
	if !ok {
		jsonError(w, "недопустимый путь темы", http.StatusBadRequest)
		return
	}
	files, err := e.theme.snapshot()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	content, found := files[rel]
	if !found {
		jsonError(w, "файл не найден", http.StatusNotFound)
		return
	}
	jsonOK(w, map[string]any{"path": rel, "content": string(content)})
}

// themeWriteFile validates the resulting theme set, then writes atomically and
// reloads. A template that does not parse is rejected with 400 and NOT written.
func (e *Engine) themeWriteFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "невалидный JSON-запрос", http.StatusBadRequest)
		return
	}
	rel, ok := themeRelPath(req.Path)
	if !ok {
		jsonError(w, "недопустимый путь темы", http.StatusBadRequest)
		return
	}
	if !themeEditableExt[path.Ext(rel)] {
		jsonError(w, "редактировать можно только .html и .css", http.StatusBadRequest)
		return
	}

	// Validate against a candidate set: current theme files overlaid with the edit.
	files, err := e.theme.snapshot()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	files[rel] = []byte(req.Content)
	if parsed, err := parseThemeFiles(files); err != nil {
		_ = parsed
		jsonError(w, "шаблон не компилируется: "+err.Error(), http.StatusBadRequest)
		return
	}

	if err := e.theme.seedIfAbsent(); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	clean, err := e.store.guard(filepath.Join("theme", rel))
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	abs := filepath.Join(e.store.root, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := atomicWrite(abs, []byte(req.Content), 0o644); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := e.theme.reloadNow(); err != nil {
		jsonError(w, "файл записан, но тема не перезагрузилась: "+err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "path": rel, "version": e.theme.version()})
}

// themeReset restores the embedded default theme onto disk and reloads.
func (e *Engine) themeReset(w http.ResponseWriter, r *http.Request) {
	if err := e.theme.seedFromEmbedded(); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := e.theme.reloadNow(); err != nil {
		jsonError(w, "тема восстановлена, но не перезагрузилась: "+err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "version": e.theme.version()})
}

// themeRelPath validates a theme-relative path ("layouts/page.html") and
// rejects anything escaping theme/ or using a non-editable extension.
func themeRelPath(p string) (string, bool) {
	p = strings.TrimSpace(strings.TrimPrefix(p, "/"))
	if p == "" {
		return "", false
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}

// parseThemeFiles compiles a map of rel→content into one template set, applying
// the same uniqueness rule as the runtime loader.
func parseThemeFiles(files map[string][]byte) (*template.Template, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		if strings.HasSuffix(n, ".html") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("в теме нет .html-шаблонов")
	}
	seen := make(map[string]string, len(names))
	set := template.New("theme").Funcs(themeFuncs())
	for _, rel := range names {
		name := strings.TrimSuffix(rel, ".html")
		if prev, ok := seen[name]; ok {
			return nil, fmt.Errorf("шаблон %q объявлен дважды (%s, %s)", name, prev, rel)
		}
		seen[name] = rel
		if _, err := set.New(name).Parse(string(files[rel])); err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
	}
	return set, nil
}

// snapshot returns rel→content for every *.html and *.css of the active source
// (disk theme if present, else the embedded default).
func (t *theme) snapshot() (map[string][]byte, error) {
	t.maybeReload()
	t.mu.RLock()
	disk := t.disk
	t.mu.RUnlock()
	out := map[string][]byte{}

	collect := func(fsys fs.FS, prefix string) error {
		return fs.WalkDir(fsys, prefix, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(path.Ext(p))
			if !themeEditableExt[ext] {
				return nil
			}
			b, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			rel := strings.TrimPrefix(p, prefix+"/")
			out[rel] = b
			return nil
		})
	}
	if disk {
		if err := collect(os.DirFS(t.root), "."); err != nil {
			return nil, err
		}
		return out, nil
	}
	if err := collect(themeDefaultFS, "theme-default"); err != nil {
		return nil, err
	}
	return out, nil
}

// onDisk reports whether an on-disk theme is currently active.
func (t *theme) onDisk() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.disk
}

// reloadNow recomputes the fingerprint and recompiles immediately.
func (t *theme) reloadNow() error {
	fp, disk, err := t.fingerprint()
	if err != nil {
		return err
	}
	return t.compile(disk, fp)
}

// seedIfAbsent copies the embedded default theme to disk when no disk theme
// exists yet, so the first single-file edit yields a complete theme.
func (t *theme) seedIfAbsent() error {
	if _, err := os.Stat(filepath.Join(t.root, "layouts")); err == nil {
		return nil
	}
	return t.seedFromEmbedded()
}

// seedFromEmbedded writes every embedded default theme file to <root>.
func (t *theme) seedFromEmbedded() error {
	if err := os.MkdirAll(t.root, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(themeDefaultFS, "theme-default", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(themeDefaultFS, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "theme-default/")
		dst := filepath.Join(t.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return atomicWrite(dst, b, 0o644)
	})
}

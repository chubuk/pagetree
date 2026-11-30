package pagetree

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// theme loads layouts/partials from <root>/theme (disk) or the embedded
// theme-default, compiles them into one html/template set and swaps the
// compiled set atomically. A broken theme never replaces a working one.
type theme struct {
	root string
	log  *slog.Logger

	reloadMu sync.Mutex // serialises parses

	mu        sync.RWMutex
	set       *template.Template
	ver       string // cache-busting version (hash of theme files)
	disk      bool
	fp        string // fingerprint of files last compiled/observed
	lastCheck time.Time
}

// newTheme builds the theme set. A broken on-disk theme falls back to the
// embedded default instead of failing construction.
func newTheme(root string, log *slog.Logger) (*theme, error) {
	t := &theme{root: root, log: log, lastCheck: time.Now()}
	fp, disk, err := t.fingerprint()
	if err != nil {
		disk = false
	}
	if err := t.compile(disk, fp); err != nil {
		if !disk {
			return nil, err
		}
		log.Warn("theme: on-disk theme invalid, using embedded default", "error", err)
		if err := t.compile(false, fp); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// themeFuncs is the fixed, safe helper surface available to theme templates.
// Deliberately no "safeHTML": content is already sanitised and rendered as
// template.HTML; everything else must rely on contextual auto-escaping.
func themeFuncs() template.FuncMap {
	return template.FuncMap{
		"lower": strings.ToLower,
		"upper": strings.ToUpper,
		"truncate": func(n int, s string) string {
			r := []rune(s)
			if n <= 0 || len(r) <= n {
				return s
			}
			return string(r[:n]) + "…"
		},
	}
}

// compile parses the chosen source into a fresh set and swaps it in on success.
func (t *theme) compile(disk bool, ver string) error {
	t.reloadMu.Lock()
	defer t.reloadMu.Unlock()

	var fsys fs.FS
	var prefix string
	if disk {
		fsys = os.DirFS(t.root)
		prefix = "."
	} else {
		fsys = themeDefaultFS
		prefix = "theme-default"
	}

	set, err := parseTheme(fsys, prefix)
	if err != nil {
		return err
	}

	t.mu.Lock()
	t.set = set
	t.ver = shortHash(ver)
	t.disk = disk
	t.fp = ver
	t.lastCheck = time.Now()
	t.mu.Unlock()
	return nil
}

// maybeReload re-scans the theme at most once per second and recompiles when
// any theme file changed. Cheap (stat-only) and lock-free in the common case.
func (t *theme) maybeReload() {
	t.mu.Lock()
	if time.Since(t.lastCheck) < time.Second {
		t.mu.Unlock()
		return
	}
	t.lastCheck = time.Now()
	oldFP := t.fp
	t.mu.Unlock()

	fp, disk, err := t.fingerprint()
	if err != nil || fp == oldFP {
		return
	}
	if err := t.compile(disk, fp); err != nil {
		t.log.Warn("theme: reload failed, keeping previous", "error", err)
	}
}

// render executes the named layout ("layouts/page", "layouts/list", ...).
func (t *theme) render(layout string, data any) ([]byte, error) {
	t.maybeReload()

	t.mu.RLock()
	set := t.set
	t.mu.RUnlock()
	if set == nil || set.Lookup(layout) == nil {
		return nil, fmt.Errorf("pagetree: theme layout %q not found", layout)
	}
	var buf bytes.Buffer
	if err := set.ExecuteTemplate(&buf, layout, data); err != nil {
		return nil, fmt.Errorf("pagetree: execute layout %q: %w", layout, err)
	}
	return buf.Bytes(), nil
}

// hasLayout reports whether layouts/<name> exists in the current theme.
func (t *theme) hasLayout(name string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.set != nil && t.set.Lookup("layouts/"+name) != nil
}

// readAsset reads an asset from the on-disk theme, falling back to the
// embedded default when the file is absent (a deleted file must not 404 forever).
func (t *theme) readAsset(rel string) ([]byte, error) {
	t.maybeReload()
	t.mu.RLock()
	disk := t.disk
	t.mu.RUnlock()
	if disk {
		if b, err := fs.ReadFile(os.DirFS(filepath.Join(t.root, "assets")), rel); err == nil {
			return b, nil
		}
	}
	sub, err := fs.Sub(themeDefaultFS, "theme-default/assets")
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(sub, rel)
}

// fingerprint hashes file names, sizes and mtimes of the theme source.
// disk is false when no on-disk theme is present.
func (t *theme) fingerprint() (string, bool, error) {
	if _, err := os.Stat(filepath.Join(t.root, "layouts")); err != nil {
		return "embedded", false, nil
	}
	h := sha256.New()
	err := filepath.WalkDir(t.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".html", ".css", ".js", ".json":
		default:
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s:%d:%d\n", p, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", true, err
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

// parseTheme reads every *.html from an FS prefix and compiles the set.
func parseTheme(fsys fs.FS, prefix string) (*template.Template, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(fsys, prefix, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".html") {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, prefix+"/")
		files[rel] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("pagetree: theme has no .html templates under %q", prefix)
	}
	return parseThemeFiles(files)
}

func shortHash(s string) string {
	if s == "embedded" || len(s) < 12 {
		return s
	}
	return s[:12]
}

var (
	embeddedOnce sync.Once
	embeddedSet  *template.Template
)

// renderEmbedded renders a layout from the embedded default theme. Used for
// error pages so a broken on-disk theme cannot break error output.
func renderEmbedded(layout string) []byte {
	const plain = `<!DOCTYPE html><html><head><meta charset="utf-8"><title>Ошибка</title></head>` +
		`<body><h1>500 — Внутренняя ошибка</h1></body></html>`
	embeddedOnce.Do(func() {
		if set, err := parseTheme(themeDefaultFS, "theme-default"); err == nil {
			embeddedSet = set
		}
	})
	if embeddedSet == nil {
		return []byte(plain)
	}
	var buf bytes.Buffer
	if err := embeddedSet.ExecuteTemplate(&buf, layout, PageData{Title: "Ошибка"}); err != nil {
		return []byte(plain)
	}
	return buf.Bytes()
}

// version returns the cache-busting version of the compiled theme.
func (t *theme) version() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.ver
}

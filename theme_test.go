package pagetree

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// htmlRenderer passes markdown through as HTML (enough to test templating).
type htmlRenderer struct{}

func (htmlRenderer) Render(md []byte) ([]byte, error) { return md, nil }

func newThemeEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"pages", "news", "media"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	eng, err := New(Config{
		Root:     root,
		DataDir:  t.TempDir(),
		SiteURL:  "https://test.ru",
		Renderer: htmlRenderer{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return eng, root
}

// TestRenderPageUsesTheme: a page renders through the embedded theme with the
// stylesheet link, title and body content.
func TestRenderPageUsesTheme(t *testing.T) {
	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/about.md", []byte("Hello body"), &PageMeta{Title: "О нас"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/pages/about", nil)
	eng.PageHandler().ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<title>О нас</title>",
		"Hello body",
		`href="/theme/assets/css/main.css?v=`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q\n%s", want, body)
		}
	}
}

// TestListingEscapesTitle: a malicious sidecar title must be HTML-escaped in
// listings (regression guard for the old %s string-builder XSS).
func TestListingEscapesTitle(t *testing.T) {
	eng, _ := newThemeEngine(t)
	evil := `</a><img src=x onerror=alert(1)>`
	if err := eng.store.WritePage("pages/evil.md", []byte("x"), &PageMeta{Title: evil}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/", nil))

	body := rec.Body.String()
	if strings.Contains(body, "<img src=x") {
		t.Fatalf("raw title leaked into listing (XSS):\n%s", body)
	}
	if !strings.Contains(body, "&lt;img") {
		t.Fatalf("expected escaped title in listing:\n%s", body)
	}
}

// TestLayoutTraversalRejected: a traversal payload in the sidecar layout field
// is ignored (falls back to the page layout).
func TestLayoutTraversalRejected(t *testing.T) {
	for _, bad := range []string{"../../pages/about", "layouts/page", "a/b", ""} {
		if validLayoutName(bad) {
			t.Errorf("validLayoutName(%q) = true, want false", bad)
		}
	}
	if !validLayoutName("landing") {
		t.Error("validLayoutName(landing) = false, want true")
	}

	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/x.md", []byte("x"),
		&PageMeta{Title: "X", Layout: "../../etc/passwd"}); err != nil {
		t.Fatal(err)
	}
	p, _ := eng.store.ReadPage("pages/x.md")
	if got := eng.layoutFor(p); got != "layouts/page" {
		t.Errorf("layoutFor(traversal) = %q, want layouts/page", got)
	}
}

// TestBrokenDiskThemeFallsBack: an invalid content/theme must not break the
// engine — it falls back to the embedded default.
func TestBrokenDiskThemeFallsBack(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"pages", "news", "media", "theme/layouts"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	// Invalid Go template syntax.
	if err := os.WriteFile(filepath.Join(root, "theme/layouts/page.html"), []byte("{{.Broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, err := New(Config{Root: root, DataDir: t.TempDir(), SiteURL: "https://t.ru", Renderer: htmlRenderer{}})
	if err != nil {
		t.Fatalf("New must not fail on broken theme: %v", err)
	}
	if err := eng.store.WritePage("pages/a.md", []byte("body"), &PageMeta{Title: "A"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/a", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "body") {
		t.Fatalf("fallback render failed: %d %s", rec.Code, rec.Body.String())
	}
}

// TestThemeAssets: css is served with nosniff + ETag; disallowed extensions
// and traversal are rejected.
func TestThemeAssets(t *testing.T) {
	eng, _ := newThemeEngine(t)
	h := eng.ThemeHandler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/theme/assets/css/tokens.css", nil))
	if rec.Code != 200 || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("tokens.css: code=%d nosniff=%q", rec.Code, rec.Header().Get("X-Content-Type-Options"))
	}
	if !strings.Contains(rec.Body.String(), ":root") {
		t.Error("tokens.css missing :root")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "must-revalidate") {
		t.Errorf("tokens.css Cache-Control = %q, want must-revalidate", cc)
	}
	if etag := rec.Header().Get("ETag"); etag == "" {
		t.Error("tokens.css missing ETag")
	}

	// ETag round-trip: If-None-Match → 304.
	rec2 := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/theme/assets/css/tokens.css", nil)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusNotModified {
		t.Errorf("If-None-Match → %d, want 304", rec2.Code)
	}

	for _, bad := range []string{
		"/theme/assets/evil.php",
		"/theme/assets/../../etc/passwd",
		"/theme/assets/",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", bad, nil))
		if rec.Code != 404 {
			t.Errorf("%s: code = %d, want 404", bad, rec.Code)
		}
	}
}

// TestPageMetaLayoutPreservedOnWrite: saving a page without a layout key must
// not wipe an existing layout override.
func TestPageMetaLayoutPreservedOnWrite(t *testing.T) {
	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/x.md", []byte("v1"), &PageMeta{Title: "X", Layout: "landing"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/x.md", []byte("v2"), &PageMeta{Title: "X2"}); err != nil {
		t.Fatal(err)
	}
	p, err := eng.store.ReadPage("pages/x.md")
	if err != nil {
		t.Fatal(err)
	}
	if p.Meta.Layout != "landing" {
		t.Errorf("Layout = %q, want landing (preserved)", p.Meta.Layout)
	}
}

// TestThemeConcurrentRenderRace exercises render during reload under -race.
func TestThemeConcurrentRenderRace(t *testing.T) {
	eng, _ := newThemeEngine(t)
	data := eng.buildPageData(&Page{URL: "/pages/x", Meta: PageMeta{Title: "T"}})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				// force the debounce window open so maybeReload re-scans
				eng.theme.mu.Lock()
				eng.theme.lastCheck = time.Time{}
				eng.theme.mu.Unlock()
				_, _ = eng.theme.render("layouts/page", data)
				_ = eng.theme.version()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			_ = eng.theme.compile(false, "embedded")
		}
	}()
	wg.Wait()
}

// TestDiskThemeOverride: a complete content/theme on disk replaces the
// embedded default, and a per-page sidecar layout is honored.
func TestDiskThemeOverride(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"pages", "news", "media", "theme/layouts", "theme/partials", "theme/assets/css"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, body string) {
		if err := os.WriteFile(filepath.Join(root, "theme", rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("layouts/layout-head.html", `<html><head><title>{{.Title}}</title></head><body>DISK-THEME`)
	write("layouts/layout-foot.html", `</body></html>`)
	write("layouts/page.html", `{{template "layouts/layout-head" .}}<main>{{.Content}}</main>{{template "layouts/layout-foot" .}}`)
	write("layouts/landing.html", `{{template "layouts/layout-head" .}}<div class="landing">{{.Content}}</div>{{template "layouts/layout-foot" .}}`)
	write("assets/css/main.css", `:root{--x:1}`)

	eng, err := New(Config{Root: root, DataDir: t.TempDir(), SiteURL: "https://t.ru", Renderer: htmlRenderer{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/a.md", []byte("body"), &PageMeta{Title: "A"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/a", nil))
	if !strings.Contains(rec.Body.String(), "DISK-THEME") {
		t.Fatalf("disk theme not used:\n%s", rec.Body.String())
	}

	// Per-page layout override.
	if err := eng.store.WritePage("pages/b.md", []byte("Bbody"), &PageMeta{Title: "B", Layout: "landing"}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/b", nil))
	if !strings.Contains(rec.Body.String(), `class="landing"`) {
		t.Fatalf("layout override not applied:\n%s", rec.Body.String())
	}

	// Reload picks up an edited file (debounce forced open).
	write("layouts/layout-head.html", `<html><head><title>{{.Title}}</title></head><body>EDITED`)
	eng.theme.mu.Lock()
	eng.theme.lastCheck = time.Time{}
	eng.theme.mu.Unlock()
	rec = httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/a", nil))
	if !strings.Contains(rec.Body.String(), "EDITED") {
		t.Fatalf("reload not applied:\n%s", rec.Body.String())
	}
}

// TestThemeFuncAllowlist: the template function surface is fixed and small,
// and crucially contains no safeHTML (which would defeat auto-escaping).
func TestThemeFuncAllowlist(t *testing.T) {
	fns := themeFuncs()
	for _, name := range []string{"safeHTML", "safeJS", "safeURL", "html", "js", "urlquery"} {
		if _, ok := fns[name]; ok {
			t.Errorf("forbidden helper %q present in theme FuncMap", name)
		}
	}
	for _, name := range []string{"lower", "upper", "truncate"} {
		if _, ok := fns[name]; !ok {
			t.Errorf("expected helper %q missing", name)
		}
	}
}

// TestTemplateCannotCallArbitraryFunc: templates have no filesystem/exec/env
// access — referencing such functions fails to compile.
func TestTemplateCannotCallArbitraryFunc(t *testing.T) {
	for _, body := range []string{
		`{{readFile "/etc/passwd"}}`,
		`{{safeHTML .Title}}`,
		`{{exec "ls"}}`,
		`{{env "SECRET"}}`,
	} {
		_, err := parseThemeFiles(map[string][]byte{"layouts/page.html": []byte(body)})
		if err == nil {
			t.Errorf("template %q compiled but should not (no such helper)", body)
		}
	}
}

// TestPublicPagesNoInlineScripts: CSP прод-nginx (script-src 'self') блокирует
// инлайн-<script> — переключатель темы должен жить во внешнем theme-init.js.
// <script type="application/ld+json"> — data-блок, не исполняется: разрешён.
func TestPublicPagesNoInlineScripts(t *testing.T) {
	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/index.md", []byte("# Главная"), &PageMeta{Title: "Главная"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	eng.HomeHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("home status = %d, want 200", rec.Code)
	}
	for i, tag := range strings.Split(rec.Body.String(), "<script") {
		if i == 0 {
			continue // преамбула HTML
		}
		head := strings.TrimSpace(tag)
		if strings.HasPrefix(head, `type="application/ld+json"`) {
			continue
		}
		if !strings.HasPrefix(head, "src=") {
			t.Errorf("public page: inline <script> without src violates CSP script-src 'self'")
		}
	}

	// theme-init.js раздаётся из встроенной темы (fallback при отсутствии на диске)
	arec := httptest.NewRecorder()
	eng.ThemeHandler().ServeHTTP(arec, httptest.NewRequest(http.MethodGet, "/theme/assets/js/theme-init.js", nil))
	if arec.Code != http.StatusOK {
		t.Errorf("GET /theme/assets/js/theme-init.js = %d, want 200", arec.Code)
	}
	if ct := arec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("theme-init.js Content-Type = %q, want javascript", ct)
	}
}

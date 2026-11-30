package pagetree

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func themeReq(t *testing.T, h http.Handler, method, url, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, url, nil)
	} else {
		r = httptest.NewRequest(method, url, strings.NewReader(body))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// TestThemeAPIPutValid: writing a valid CSS file succeeds, persists, and reloads.
func TestThemeAPIPutValid(t *testing.T) {
	eng, root := newThemeEngine(t)
	h := eng.ThemeAPI()

	body := `{"path":"assets/css/main.css","content":":root{--primary:#0a7}"}`
	rec := themeReq(t, h, "PUT", "/file", body)
	if rec.Code != 200 {
		t.Fatalf("PUT css: %d %s", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(root, "theme", "assets", "css", "main.css"))
	if err != nil || !strings.Contains(string(data), "--primary") {
		t.Fatalf("css not written: %v %q", err, data)
	}
	if !eng.theme.onDisk() {
		t.Error("theme should now be on disk")
	}

	// Reading it back.
	rec = themeReq(t, h, "GET", "/file?path=assets/css/main.css", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "--primary") {
		t.Fatalf("GET css: %d %s", rec.Code, rec.Body.String())
	}
}

// TestThemeAPIPutInvalidTemplate: an unparseable template is rejected with 400
// and NOT written.
func TestThemeAPIPutInvalidTemplate(t *testing.T) {
	eng, root := newThemeEngine(t)
	h := eng.ThemeAPI()

	body := `{"path":"layouts/page.html","content":"{{.Broken"}`
	rec := themeReq(t, h, "PUT", "/file", body)
	if rec.Code != 400 {
		t.Fatalf("expected 400 for broken template, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "theme", "layouts", "page.html")); err == nil {
		// file may exist from seeding; ensure it does not contain the broken edit
		b, _ := os.ReadFile(filepath.Join(root, "theme", "layouts", "page.html"))
		if strings.Contains(string(b), "{{.Broken") {
			t.Fatal("broken template was written to disk")
		}
	}
}

// TestThemeAPIPutRejectsExtAndTraversal.
func TestThemeAPIPutRejectsExtAndTraversal(t *testing.T) {
	eng, _ := newThemeEngine(t)
	h := eng.ThemeAPI()

	cases := []struct{ path, body string }{
		{"assets/app.js", `{"path":"assets/app.js","content":"alert(1)"}`},
		{"../evil.html", `{"path":"../evil.html","content":"x"}`},
		{"/etc/passwd", `{"path":"/etc/passwd","content":"x"}`},
		{"", `{"path":"","content":"x"}`},
	}
	for _, c := range cases {
		rec := themeReq(t, h, "PUT", "/file", c.body)
		if rec.Code != 400 {
			t.Errorf("path %q: code = %d, want 400", c.path, rec.Code)
		}
	}
}

// TestThemeAPIListAndReset.
func TestThemeAPIListAndReset(t *testing.T) {
	eng, root := newThemeEngine(t)
	h := eng.ThemeAPI()

	rec := themeReq(t, h, "GET", "/files", "")
	if rec.Code != 200 {
		t.Fatalf("files: %d", rec.Code)
	}
	var listing struct {
		Files   []struct{ Path string } `json:"files"`
		OnDisk  bool                    `json:"on_disk"`
		Version string                  `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if listing.OnDisk {
		t.Error("on_disk should be false for embedded theme")
	}
	if len(listing.Files) == 0 {
		t.Fatal("expected theme files")
	}

	// Reset seeds the embedded default onto disk.
	rec = themeReq(t, h, "POST", "/reset", "")
	if rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "theme", "layouts", "page.html")); err != nil {
		t.Fatalf("reset did not seed theme: %v", err)
	}
	if !eng.theme.onDisk() {
		t.Error("theme should be on disk after reset")
	}
}

// TestThemeWriteRequiresSeed: first single-file edit must produce a complete
// theme (no broken disk theme).
func TestThemeWriteRequiresSeed(t *testing.T) {
	eng, _ := newThemeEngine(t)
	h := eng.ThemeAPI()
	if err := eng.store.WritePage("pages/a.md", []byte("body"), &PageMeta{Title: "A"}); err != nil {
		t.Fatal(err)
	}

	// Edit just one file.
	rec := themeReq(t, h, "PUT", "/file", `{"path":"layouts/page.html","content":"{{template \"layouts/layout-head\" .}}<main>SEEDED{{.Content}}</main>{{template \"layouts/layout-foot\" .}}"}`)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/pages/a", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "SEEDED") {
		t.Fatalf("page after edit: %d %s", rec.Code, rec.Body.String())
	}
}

// TestAdminUIServesThemeEditor: the theme editor shell and script are embedded
// and served by the admin UI handler.
func TestAdminUIServesThemeEditor(t *testing.T) {
	eng, _ := newThemeEngine(t)
	h := eng.AdminUIHandler()
	for _, p := range []string{"/content/admin/theme.html", "/content/admin/theme.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 {
			t.Errorf("%s: code = %d", p, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/content/admin/theme.html", nil))
	if !strings.Contains(rec.Body.String(), "Дизайн") {
		t.Error("theme.html shell missing title")
	}
}

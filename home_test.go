package pagetree

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHomeHandler: content/pages/index.md is served at "/", canonical is "/".
func TestHomeHandler(t *testing.T) {
	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/index.md", []byte("# Главная\n\nПривет"), &PageMeta{Title: "Главная"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/about.md", []byte("# О нас"), &PageMeta{Title: "О нас", Menu: true, Order: 1}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	eng.HomeHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("home status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Привет") {
		t.Error("home body missing rendered markdown")
	}
	if !strings.Contains(body, `rel="canonical" href="https://test.ru/"`) {
		t.Errorf("canonical should be site root")
	}
	if strings.Contains(body, `href="/pages/index"`) {
		t.Error("home page must not link to /pages/index")
	}

	// Menu: «Главная» first and no /pages/index duplicate.
	m := eng.cachedMenu()
	if len(m.Pages) == 0 || m.Pages[0].Title != "Главная" || m.Pages[0].URL != "/" {
		t.Fatalf("menu should start with Главная → /, got %+v", m.Pages)
	}
	for _, it := range append(m.Visible, m.More...) {
		if it.URL == "/pages/index" {
			t.Error("index.md must not appear in the nav")
		}
	}

	// All index forms redirect to "/".
	for _, p := range []string{"/pages/index", "/pages/index/", "/pages/index.md", "/pages/index.md/"} {
		rec := httptest.NewRecorder()
		eng.PageHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/" {
			t.Errorf("%s → %d %q, want 301 /", p, rec.Code, rec.Header().Get("Location"))
		}
	}

	// Root listing hides index.md.
	rec = httptest.NewRecorder()
	eng.PageHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/pages", nil))
	if strings.Contains(rec.Body.String(), "/pages/index") {
		t.Error("root listing must not list index.md")
	}
}

// TestHomeHandlerMissing: no index.md → 404 (nginx falls back to the SPA shell).
func TestHomeHandlerMissing(t *testing.T) {
	eng, _ := newThemeEngine(t)
	rec := httptest.NewRecorder()
	eng.HomeHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// TestErrorPages: 404/500 come from content/pages/<code>.md with the right
// status and noindex; missing file falls back to the built-in page.
func TestErrorPages(t *testing.T) {
	eng, _ := newThemeEngine(t)
	_ = eng.store.WritePage("pages/404.md", []byte("# Нет такой страницы"), &PageMeta{Title: "404"})
	_ = eng.store.WritePage("pages/500.md", []byte("# Сломалось"), &PageMeta{Title: "500"})

	rec := httptest.NewRecorder()
	eng.serve404(rec, httptest.NewRequest(http.MethodGet, "/pages/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Нет такой страницы") {
		t.Errorf("404: code=%d body from content not used", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "noindex") {
		t.Error("404 page must be noindex")
	}

	rec = httptest.NewRecorder()
	eng.serve500(rec)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Сломалось") {
		t.Errorf("500: code=%d body from content not used", rec.Code)
	}

	// No files → built-in fallbacks still answer.
	eng2, _ := newThemeEngine(t)
	rec = httptest.NewRecorder()
	eng2.serve404(rec, httptest.NewRequest(http.MethodGet, "/pages/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Страница не найдена") {
		t.Error("404 fallback broken")
	}
	rec = httptest.NewRecorder()
	eng2.serve500(rec)
	if rec.Code != http.StatusInternalServerError {
		t.Error("500 fallback broken")
	}
}

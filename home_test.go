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

	// All index HTML forms redirect to "/"; /pages/index.md отдаёт сырой markdown.
	for _, p := range []string{"/pages/index", "/pages/index/", "/pages/index.md/"} {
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

// TestPublicMarkdownAlternate: alternate-ссылки отдают сырой markdown.
func TestPublicMarkdownAlternate(t *testing.T) {
	eng, _ := newThemeEngine(t)
	if err := eng.store.WritePage("pages/index.md", []byte("# Главная\n\nПривет"), &PageMeta{Title: "Главная"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/about.md", []byte("# О нас\n\nТекст"), &PageMeta{Title: "О нас", Menu: true, Order: 1}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/hidden.md", []byte("# Черновик"), &PageMeta{Title: "Черновик", Draft: true}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("news/updates/post.md", []byte("# Пост\n\nНовость"), &PageMeta{Title: "Пост", Date: "2026-12-19"}); err != nil {
		t.Fatal(err)
	}

	checkMD := func(url, want string) {
		t.Helper()
		rec := httptest.NewRecorder()
		eng.PageHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s → %d, want 200", url, rec.Code)
			return
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
			t.Errorf("%s Content-Type = %q, want text/markdown", url, ct)
		}
		if rec.Body.String() != want {
			t.Errorf("%s body = %q, want %q", url, rec.Body.String(), want)
		}
	}
	checkMD("/pages/about.md", "# О нас\n\nТекст")
	checkMD("/pages/index.md", "# Главная\n\nПривет")

	rec := httptest.NewRecorder()
	eng.NewsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/updates/post.md", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "# Пост\n\nНовость" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
		t.Errorf("news .md → %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	for _, url := range []string{"/pages/hidden.md", "/pages/nope.md", "/news/updates/nope.md"} {
		rec := httptest.NewRecorder()
		if strings.HasPrefix(url, "/news") {
			eng.NewsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		} else {
			eng.PageHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s → %d, want 404", url, rec.Code)
		}
	}

	// alternate-ссылки: страница/главная/новость ведут на рабочие .md-адреса,
	// у листингов ссылки нет.
	get := func(h http.Handler, url string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		return rec.Body.String()
	}
	home := get(eng.HomeHandler(), "/")
	if !strings.Contains(home, `rel="alternate" type="text/markdown" href="https://test.ru/pages/index.md"`) {
		t.Error("home alternate должен вести на /pages/index.md")
	}
	about := get(eng.PageHandler(), "/pages/about")
	if !strings.Contains(about, `rel="alternate" type="text/markdown" href="https://test.ru/pages/about.md"`) {
		t.Error("about alternate должен вести на /pages/about.md")
	}
	listing := get(eng.PageHandler(), "/pages/docs")
	if strings.Contains(listing, `type="text/markdown"`) && strings.Contains(listing, `href="https://test.ru/pages/docs.md"`) {
		t.Error("у листинга не должно быть битого alternate")
	}
}

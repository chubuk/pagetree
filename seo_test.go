package pagetree

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seoFixture — контент для SEO-тестов: обычная страница с датой, draft,
// имена с & и кириллицей, индексная страница в подкаталоге, orphan-json,
// новость.
func seoFixture(t *testing.T) *Engine {
	t.Helper()
	eng, root := newThemeEngine(t)
	meta := func(m PageMeta) *PageMeta { return &m }
	if err := eng.store.WritePage("pages/a.md", []byte("# a"), meta(PageMeta{
		Title: "А", Modified: "2026-01-02",
		SEO: SEOFields{MetaDescription: "Описание А"},
	})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/b.md", []byte("# b"), meta(PageMeta{Title: "Б", Draft: true})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/x&y.md", []byte("# xy"), meta(PageMeta{Title: "XY"})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/о-нас.md", []byte("# о нас"), meta(PageMeta{Title: "О нас"})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/docs/index.md", []byte("# docs"), meta(PageMeta{Title: "Доки"})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("pages/index.md", []byte("# главная"), meta(PageMeta{Title: "Главная"})); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("news/n1.md", []byte("# n1"), meta(PageMeta{Title: "N1", Date: "2026-02-03"})); err != nil {
		t.Fatal(err)
	}
	// orphan: json без md
	orphanJSON := filepath.Join(root, "pages/orphan.json")
	if err := os.WriteFile(orphanJSON, []byte(`{"title":"Orphan"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return eng
}

func parseSitemap(t *testing.T, data []byte) sitemapURLSet {
	t.Helper()
	var set sitemapURLSet
	if err := xml.Unmarshal(data, &set); err != nil {
		t.Fatalf("sitemap не парсится: %v\n%s", err, data)
	}
	return set
}

func locs(set sitemapURLSet) map[string]*string {
	m := map[string]*string{}
	for _, u := range set.URLs {
		m[u.Loc] = u.Lastmod
	}
	return m
}

func TestSitemapContents(t *testing.T) {
	eng := seoFixture(t)
	sm, _, err := eng.cachedSEO()
	if err != nil {
		t.Fatal(err)
	}
	set := parseSitemap(t, sm)
	m := locs(set)

	for _, want := range []string{
		"https://test.ru/pages/a",
		"https://test.ru/",            // главная — канонический URL (не /pages/)
		"https://test.ru/pages/docs/", // index в подкаталоге → URL раздела
		"https://test.ru/news/n1",
		// & в пути остаётся сырым (валидный символ path) и экранируется XML-слоем
		// в &amp; (по спецификации sitemap); после XML-парса это снова "&".
		"https://test.ru/pages/x&y",
		"https://test.ru/pages/%D0%BE-%D0%BD%D0%B0%D1%81",
	} {
		if _, ok := m[want]; !ok {
			t.Errorf("в sitemap нет %q\n%s", want, sm)
		}
	}
	if _, ok := m["https://test.ru/pages/"]; ok {
		t.Errorf("главная в sitemap как /pages/ (не канон):\n%s", sm)
	}
	// XML-escape для & в исходных байтах
	if !strings.Contains(string(sm), "x&amp;y") {
		t.Errorf("& не экранирован XML-слоем:\n%s", sm)
	}
	for _, absent := range []string{
		"https://test.ru/pages/b", // draft исключён
	} {
		if _, ok := m[absent]; ok {
			t.Errorf("draft попал в sitemap: %q", absent)
		}
	}
	// lastmod только у страницы с заполненным Modified
	if lm := m["https://test.ru/pages/a"]; lm == nil || *lm != "2026-01-02" {
		t.Errorf("lastmod для pages/a = %v, want 2026-01-02", lm)
	}
	if lm := m["https://test.ru/news/n1"]; lm != nil {
		t.Errorf("lastmod для новости без Modified = %v, want nil", lm)
	}
}

func TestSEOInvalidateOnWrite(t *testing.T) {
	eng := seoFixture(t)
	sm1, _, err := eng.cachedSEO()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sm1), "https://test.ru/pages/a</loc>") {
		t.Fatalf("pages/a нет в первом построении: %s", sm1)
	}
	// draft:true по записчерез API → инвалидация → страница исчезает ДО истечения TTL
	if err := eng.store.WritePage("pages/a.md", []byte("# a"), &PageMeta{Title: "А", Draft: true}); err != nil {
		t.Fatal(err)
	}
	sm2, _, err := eng.cachedSEO()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sm2), "https://test.ru/pages/a</loc>") {
		t.Errorf("после draft:true pages/a всё ещё в sitemap (инвалидация не сработала):\n%s", sm2)
	}
	// и возвращается после снятия draft
	if err := eng.store.WritePage("pages/a.md", []byte("# a"), &PageMeta{Title: "А", Modified: "2026-01-02"}); err != nil {
		t.Fatal(err)
	}
	sm3, _, err := eng.cachedSEO()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sm3), "https://test.ru/pages/a</loc>") {
		t.Errorf("pages/a не вернулась в sitemap:\n%s", sm3)
	}
}

func TestRobotsDefaultAndFile(t *testing.T) {
	eng, _ := newThemeEngine(t)
	resp := httptest.NewRecorder()
	eng.RobotsHandler().ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	body := resp.Body.String()
	if resp.Code != http.StatusOK {
		t.Fatalf("robots: code %d", resp.Code)
	}
	for _, want := range []string{"Sitemap: https://test.ru/sitemap.xml", "Disallow: /uninstall", "Disallow: /autologin"} {
		if !strings.Contains(body, want) {
			t.Errorf("в дефолтном robots.txt нет %q:\n%s", want, body)
		}
	}
	// файл-override (DataDir движка = отдельный TempDir)
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "robots.txt"), []byte("User-agent: *\nDisallow: /\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.cfg.DataDir = dataDir
	resp = httptest.NewRecorder()
	eng.RobotsHandler().ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if got := resp.Body.String(); got != "User-agent: *\nDisallow: /\n" {
		t.Errorf("файл-override не отдался: %q", got)
	}
	// robots.txt как каталог (ошибка чтения, не IsNotExist) → дефолт, не 500
	broken := t.TempDir()
	if err := os.Mkdir(filepath.Join(broken, "robots.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	eng.cfg.DataDir = broken
	resp = httptest.NewRecorder()
	eng.RobotsHandler().ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Sitemap:") {
		t.Errorf("ошибка чтения robots: code %d, body %q", resp.Code, resp.Body.String())
	}
}

func TestLlmsShape(t *testing.T) {
	eng := seoFixture(t)
	_, ll, err := eng.cachedSEO()
	if err != nil {
		t.Fatal(err)
	}
	s := string(ll)
	if !strings.HasPrefix(s, "# Test RU\n") && !strings.HasPrefix(s, "# test.ru\n") {
		t.Errorf("llms.txt начинается не с H1 имени сайта:\n%s", s)
	}
	if !strings.Contains(s, "> Markdown-оглавление") {
		t.Errorf("нет blockquote:\n%s", s)
	}
	if !strings.Contains(s, "## Страницы") || !strings.Contains(s, "## Новости") {
		t.Errorf("нет секций v2:\n%s", s)
	}
	if !strings.Contains(s, "[А](https://test.ru/pages/a): Описание А") {
		t.Errorf("ссылка с description не на месте:\n%s", s)
	}
	if strings.Contains(s, "(https://test.ru/)") {
		t.Errorf("главная попала в оглавление:\n%s", s)
	}
	if strings.Contains(s, "[Б](") {
		t.Errorf("draft попал в llms.txt:\n%s", s)
	}
}

func TestSEOHandlersStatusAndType(t *testing.T) {
	eng := seoFixture(t)
	cases := []struct {
		path        string
		handler     http.Handler
		contentType string
	}{
		{"/sitemap.xml", eng.SitemapHandler(), "application/xml"},
		{"/robots.txt", eng.RobotsHandler(), "text/plain"},
		{"/llms.txt", eng.LlmsHandler(), "text/markdown"},
	}
	for _, c := range cases {
		resp := httptest.NewRecorder()
		c.handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, c.path, nil))
		if resp.Code != http.StatusOK {
			t.Errorf("%s: code %d", c.path, resp.Code)
		}
		if ct := resp.Header().Get("Content-Type"); !strings.Contains(ct, c.contentType) {
			t.Errorf("%s: content-type %q, want содержит %q", c.path, ct, c.contentType)
		}
		// повторный запрос идёт из кеша — байт-в-байт
		resp2 := httptest.NewRecorder()
		c.handler.ServeHTTP(resp2, httptest.NewRequest(http.MethodGet, c.path, nil))
		if resp.Body.String() != resp2.Body.String() {
			t.Errorf("%s: повторный запрос отличается", c.path)
		}
	}
	// не-GET отклоняется
	resp := httptest.NewRecorder()
	eng.SitemapHandler().ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/sitemap.xml", nil))
	if resp.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /sitemap.xml: code %d, want 405", resp.Code)
	}
}

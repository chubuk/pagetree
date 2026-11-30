package pagetree

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkRenderPage measures the full page render path (markdown stub + theme).
func BenchmarkRenderPage(b *testing.B) {
	eng, err := newThemeEngineBench(b)
	if err != nil {
		b.Fatal(err)
	}
	if err := eng.store.WritePage("pages/about.md", []byte("# About\n\nHello **world**."), &PageMeta{Title: "About"}); err != nil {
		b.Fatal(err)
	}
	p, err := eng.store.ReadPage("pages/about.md")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.renderPage(p); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkServeBlogListing measures a listing page with N=100 news items
// (dominated by per-item file reads, not template execution).
func BenchmarkServeBlogListing(b *testing.B) {
	eng, err := newThemeEngineBench(b)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		rel := fmt.Sprintf("news/releases/post-%03d.md", i)
		meta := &PageMeta{Title: fmt.Sprintf("Post %d", i), Date: "2026-11-01"}
		if err := eng.store.WritePage(rel, []byte("Body"), meta); err != nil {
			b.Fatal(err)
		}
	}
	h := eng.NewsHandler()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/news/", nil))
		if rec.Code != 200 {
			b.Fatalf("status %d", rec.Code)
		}
	}
}

// newThemeEngineBench is the non-*testing.T variant of newThemeEngine.
func newThemeEngineBench(b *testing.B) (*Engine, error) {
	b.Helper()
	root := b.TempDir()
	for _, d := range []string{"pages", "news", "media"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			return nil, err
		}
	}
	return New(Config{Root: root, DataDir: b.TempDir(), SiteURL: "https://t.ru", Renderer: htmlRenderer{}})
}

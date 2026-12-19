package pagetree

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// --- Group A: SEO files ---

func TestSEOFileOps(t *testing.T) {
	eng, _ := newThemeEngine(t)

	// allowlist: чужое имя → ошибка
	if err := eng.writeSEOFile("../evil", []byte("x")); err == nil {
		t.Error("writeSEOFile вне allowlist должен отклоняться")
	}
	if err := eng.writeSEOFile("robots.txt", []byte("User-agent: *\nDisallow: /x\n")); err != nil {
		t.Fatal(err)
	}
	content, source, err := eng.readSEOFile("robots.txt")
	if err != nil || source != "file" || !strings.Contains(string(content), "/x") {
		t.Errorf("roundtrip robots: source=%s err=%v", source, err)
	}
	if err := eng.deleteSEOFile("robots.txt"); err != nil {
		t.Fatal(err)
	}
	_, source, err = eng.readSEOFile("robots.txt")
	if err != nil || source != "default" {
		t.Errorf("после сброса source=%s err=%v, want default", source, err)
	}
}

func TestSEOLlmsOverride(t *testing.T) {
	eng, _ := newThemeEngine(t)
	_, source, err := eng.readSEOFile("llms.txt")
	if err != nil || source != "generated" {
		t.Fatalf("без файла source=%s err=%v, want generated", source, err)
	}
	if err := eng.writeSEOFile("llms.txt", []byte("# Custom")); err != nil {
		t.Fatal(err)
	}
	content, source, err := eng.readSEOFile("llms.txt")
	if err != nil || source != "file" || string(content) != "# Custom" {
		t.Errorf("override llms: source=%s content=%q err=%v", source, content, err)
	}
	// сброс → снова сгенерированный (кеш не держит файл)
	if err := eng.deleteSEOFile("llms.txt"); err != nil {
		t.Fatal(err)
	}
	if _, source, _ = eng.readSEOFile("llms.txt"); source != "generated" {
		t.Errorf("после сброса source=%s, want generated", source)
	}
}

func seoAPIEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	eng, _ := newThemeEngine(t)
	_, rawRW, err := eng.keystore.GenerateKey("seo-rw", KeyPolicy{Pages: "rw", News: "rw", Media: "rw", Seo: "rw"})
	if err != nil {
		t.Fatal(err)
	}
	_, rawRO, err := eng.keystore.GenerateKey("seo-r", KeyPolicy{Pages: "rw", News: "rw", Media: "rw", Seo: "r"})
	if err != nil {
		t.Fatal(err)
	}
	_, rawNone, err := eng.keystore.GenerateKey("seo-none", KeyPolicy{Pages: "rw", News: "rw", Media: "rw"})
	if err != nil {
		t.Fatal(err)
	}
	return eng, rawRW + "|" + rawRO + "|" + rawNone
}

func TestAdminSeoAPI(t *testing.T) {
	eng, keys := seoAPIEngine(t)
	rawRW := strings.Split(keys, "|")[0]
	api := eng.SeoAPI()

	do := func(method, url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}

	// GET list: оба файла с источниками
	rec := do("GET", "/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET list = %d", rec.Code)
	}
	var list struct {
		Files []map[string]string `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Files) != 2 {
		t.Fatalf("list: err=%v files=%d", err, len(list.Files))
	}
	if list.Files[0]["name"] != "robots.txt" || list.Files[0]["source"] != "default" {
		t.Errorf("robots source = %v", list.Files[0])
	}
	if list.Files[1]["source"] != "generated" {
		t.Errorf("llms source = %v", list.Files[1])
	}

	// PUT → GET → DELETE; 400 на чужое имя
	if rec = do("PUT", "/robots.txt", `{"content":"User-agent: *\nDisallow: /private\n"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	rec = do("GET", "/robots.txt", "")
	var file map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &file)
	if file["source"] != "file" || !strings.Contains(file["content"], "/private") {
		t.Errorf("GET после PUT: %v", file)
	}
	if rec = do("DELETE", "/robots.txt", ""); rec.Code != http.StatusOK {
		t.Errorf("DELETE = %d", rec.Code)
	}
	rec = do("PUT", "/evil.txt", `{"content":"x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT чужого имени = %d, want 400", rec.Code)
	}

	// body >1MB → 413
	big := strings.Repeat("x", 1<<20+1024)
	rec = do("PUT", "/robots.txt", `{"content":"`+big+`"}`)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("PUT >1MB = %d, want 413", rec.Code)
	}
	_ = rawRW
}

func TestAgentSeoPolicy(t *testing.T) {
	eng, keys := seoAPIEngine(t)
	rawRW, rawRO, rawNone := strings.Split(keys, "|")[0], strings.Split(keys, "|")[1], strings.Split(keys, "|")[2]
	api := eng.AgentAPI()

	do := func(method, url, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("GET", "/seo/robots.txt", "", rawRW); rec.Code != http.StatusOK {
		t.Errorf("GET seo rw-ключом = %d", rec.Code)
	}
	if rec := do("PUT", "/seo/robots.txt", `{"content":"x"}`, rawRW); rec.Code != http.StatusOK {
		t.Errorf("PUT seo rw-ключом = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := do("PUT", "/seo/robots.txt", `{"content":"x"}`, rawRO); rec.Code != http.StatusForbidden {
		t.Errorf("PUT seo r-ключом = %d, want 403", rec.Code)
	}
	if rec := do("GET", "/seo/robots.txt", "", rawRO); rec.Code != http.StatusOK {
		t.Errorf("GET seo r-ключом = %d, want 200", rec.Code)
	}
	if rec := do("GET", "/seo", "", rawNone); rec.Code != http.StatusForbidden {
		t.Errorf("GET seo без области = %d, want 403 (fail-closed)", rec.Code)
	}
	if rec := do("DELETE", "/seo/robots.txt", "", rawRW); rec.Code != http.StatusOK {
		t.Errorf("DELETE seo = %d", rec.Code)
	}
}

func TestLlmsOverrideServing(t *testing.T) {
	eng, _ := newThemeEngine(t)
	h := eng.LlmsHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	gen := rec.Body.String()
	if !strings.HasPrefix(gen, "# ") {
		t.Fatalf("сгенерированный llms начинается не с H1: %q", gen[:min(40, len(gen))])
	}
	if err := eng.writeSEOFile("llms.txt", []byte("# My custom listing")); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if rec.Body.String() != "# My custom listing" {
		t.Errorf("override не отдался: %q", rec.Body.String())
	}
	_ = eng.deleteSEOFile("llms.txt")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if rec.Body.String() != gen {
		t.Error("после сброса не вернулся сгенерированный llms")
	}
}

func TestSeoPageServed(t *testing.T) {
	eng, _ := newThemeEngine(t)
	rec := httptest.NewRecorder()
	eng.AdminUIHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/content/admin/seo.html", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SEO-файлы") {
		t.Errorf("seo.html = %d", rec.Code)
	}
}

func TestMCPSEOHandlers(t *testing.T) {
	eng, _ := newThemeEngine(t)

	ctx := context.WithValue(context.Background(), apiKeyContextKey, &APIKey{ID: "k", Policy: KeyPolicy{Seo: "rw", Pages: "rw", News: "rw", Media: "rw"}})
	call := func(h func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), name string, args map[string]any) *mcp.CallToolResult {
		req := mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}}
		res, err := h(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := call(eng.mcpGetSEOFile(), "get_seo_file", map[string]any{"name": "robots.txt"}); res.IsError {
		t.Errorf("get_seo_file: %v", res.Content)
	}
	if res := call(eng.mcpSaveSEOFile(), "save_seo_file", map[string]any{"name": "llms.txt", "content": "# x"}); res.IsError {
		t.Errorf("save_seo_file: %v", res.Content)
	}
	if res := call(eng.mcpResetSEOFile(), "reset_seo_file", map[string]any{"name": "llms.txt"}); res.IsError {
		t.Errorf("reset_seo_file: %v", res.Content)
	}
	// динамический scope секций через mcpToolScope
	if _, _, ok := mcpToolScope("save_section", mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "save_section", Arguments: map[string]any{"path": "news/updates"}}}); !ok {
		t.Error("save_section news → динамический ресурс news")
	}
	if res, _, ok := mcpToolScope("save_section", mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "save_section", Arguments: map[string]any{"path": "theme/x"}}}); ok || res != "" {
		t.Error("неизвестный префикс секции → not ok")
	}
	// seo-тулзы без области → deny (mcpGuardCall из policy_test.go)
	if res := mcpGuardCall(t, &APIKey{ID: "k", Policy: KeyPolicy{Pages: "rw"}}, "save_seo_file", map[string]any{"name": "robots.txt", "content": "x"}); !res.IsError {
		t.Error("save_seo_file без seo-области должен быть запрещён")
	}
}

// --- Group B: store guards, caps, sections, media, unified read ---

func TestDeletePageRejectsNonMD(t *testing.T) {
	eng, root := newThemeEngine(t)
	if err := os.MkdirAll(filepath.Join(root, "pages/docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pages/docs/section.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.DeletePage("pages/docs/section.json"); err == nil {
		t.Error("DELETE section.json должен возвращать error (critical-фикс)")
	}
	// идемпотентность: отсутствующий .md → ok
	if err := eng.store.DeletePage("pages/gone.md"); err != nil {
		t.Errorf("DELETE отсутствующего = %v, want ok", err)
	}
}

func TestDeletePageHonestErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root игнорирует права каталога")
	}
	eng, root := newThemeEngine(t)
	if err := eng.store.WritePage("pages/locked.md", []byte("# x"), &PageMeta{Title: "L"}); err != nil {
		t.Fatal(err)
	}
	// unlink требует write на каталог: 0555 → ошибка удаления существующего файла
	if err := os.Chmod(filepath.Join(root, "pages"), 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(root, "pages"), 0o755)
	if err := eng.store.DeletePage("pages/locked.md"); err == nil {
		t.Error("удаление существующего файла при 0555 каталоге должно давать error")
	}
}

func TestRenamePageGuards(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root игнорирует права каталога")
	}
	eng, root := newThemeEngine(t)
	if err := eng.store.WritePage("pages/a.md", []byte("# a"), &PageMeta{Title: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pages/a.json"), []byte(`{"title":"A"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.RenamePage("pages/a.json", "pages/b.json"); err == nil {
		t.Error("rename без .md в old_path должен отклоняться")
	}
	// фейл опционального json (новый каталог 0555) → error, md остался на месте
	if err := os.Mkdir(filepath.Join(root, "pages/sub"), 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(root, "pages/sub"), 0o755)
	err := eng.store.RenamePage("pages/a.md", "pages/sub/b.md")
	if err == nil {
		t.Fatal("фейл опционального json должен давать error")
	}
	if _, err := os.Stat(filepath.Join(root, "pages/a.md")); err != nil {
		t.Error(".md не должен был переместиться до ошибки опционального json")
	}
}

func TestAgentJSONCap413(t *testing.T) {
	eng, _ := newThemeEngine(t)
	_, raw, err := eng.keystore.GenerateKey("rw", KeyPolicy{Pages: "rw"})
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 2<<20+4096)
	body, _ := json.Marshal(map[string]any{"path": "pages/big.md", "md": big, "json": map[string]any{}})
	req := httptest.NewRequest("PUT", "/pages/big.md", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	eng.AgentAPI().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("PUT >2MB = %d, want 413: %s", rec.Code, rec.Body.String()[:min(120, rec.Body.Len())])
	}
}

func TestAgentUploadOverCapOK(t *testing.T) {
	eng, _ := newThemeEngine(t)
	_, raw, err := eng.keystore.GenerateKey("m", KeyPolicy{Media: "rw"})
	if err != nil {
		t.Fatal(err)
	}
	// 3MB png через multipart — upload route не задет 2MB JSON-капом
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, _ := mw.CreateFormFile("file", "photo.png")
		_, _ = part.Write(make([]byte, 3<<20))
		_, _ = mw.CreateFormFile("dir", "media")
		_, _ = part.Write([]byte{})
		_ = mw.Close()
		_ = pw.Close()
	}()
	req := httptest.NewRequest("POST", "/upload", pr)
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	eng.AgentAPI().ServeHTTP(rec, req)
	if rec.Code == http.StatusRequestEntityTooLarge || rec.Code == http.StatusBadRequest {
		t.Errorf("upload 3MB = %d, want 200: %s", rec.Code, rec.Body.String()[:min(120, rec.Body.Len())])
	}
}

func agentTestKey(t *testing.T, eng *Engine, policy KeyPolicy) string {
	t.Helper()
	_, raw, err := eng.keystore.GenerateKey("k", policy)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAgentSectionRoutes(t *testing.T) {
	eng, _ := newThemeEngine(t)
	pagesRaw := agentTestKey(t, eng, KeyPolicy{Pages: "rw", News: "none"})
	newsRaw := agentTestKey(t, eng, KeyPolicy{Pages: "none", News: "rw"})
	scopedRaw := agentTestKey(t, eng, KeyPolicy{Pages: "rw", Paths: []string{"pages/blog/"}})
	api := eng.AgentAPI()

	do := func(method, url, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}
	putBody := `{"json":{"title":"Доки","order":2,"menu":true}}`

	if rec := do("PUT", "/section/pages/docs", putBody, pagesRaw); rec.Code != http.StatusOK {
		t.Errorf("PUT pages-секции = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/section/pages/docs", "", pagesRaw); rec.Code != http.StatusOK {
		t.Errorf("GET pages-секции = %d", rec.Code)
	} else {
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if m, ok := resp["json"].(map[string]any); !ok || m["title"] != "Доки" {
			t.Errorf("GET секции: %v", resp)
		}
	}
	// news-секция ключом pages → deny; ключом news → ok
	if rec := do("PUT", "/section/news/updates", putBody, pagesRaw); rec.Code != http.StatusForbidden {
		t.Errorf("news-секция pages-ключом = %d, want 403", rec.Code)
	}
	if rec := do("PUT", "/section/news/updates", putBody, newsRaw); rec.Code != http.StatusOK {
		t.Errorf("news-секция news-ключом = %d: %s", rec.Code, rec.Body.String())
	}
	// неизвестный префикс → 403
	if rec := do("PUT", "/section/theme/x", putBody, pagesRaw); rec.Code != http.StatusForbidden {
		t.Errorf("неизвестный префикс = %d, want 403", rec.Code)
	}
	// Paths-allowlist (critic-9 #2)
	if rec := do("PUT", "/section/pages/other", putBody, scopedRaw); rec.Code != http.StatusForbidden {
		t.Errorf("секция вне Paths = %d, want 403", rec.Code)
	}
}

func TestAgentMediaParity(t *testing.T) {
	eng, _ := newThemeEngine(t)
	rawRW := agentTestKey(t, eng, KeyPolicy{Media: "rw"})
	rawNone := agentTestKey(t, eng, KeyPolicy{Pages: "rw"})
	api := eng.AgentAPI()

	if _, err := eng.store.SaveMedia("media", "photo.jpg", []byte("jpgdata")); err != nil {
		t.Fatal(err)
	}
	do := func(method, url, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("GET", "/media?path=media", rawRW); rec.Code != http.StatusOK {
		t.Errorf("GET /media = %d", rec.Code)
	}
	// DELETE по сегменту
	if rec := do("DELETE", "/media/media/photo.jpg", rawRW); rec.Code != http.StatusOK {
		t.Errorf("DELETE /media/{path} = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := eng.store.SaveMedia("media", "photo2.jpg", []byte("d2")); err != nil {
		t.Fatal(err)
	}
	// DELETE по ?path=
	if rec := do("DELETE", "/media?path=media/photo2.jpg", rawRW); rec.Code != http.StatusOK {
		t.Errorf("DELETE /media?path = %d", rec.Code)
	}
	// deny без media-области
	if _, err := eng.store.SaveMedia("media", "photo3.jpg", []byte("d3")); err != nil {
		t.Fatal(err)
	}
	if rec := do("DELETE", "/media?path=media/photo3.jpg", rawNone); rec.Code != http.StatusForbidden {
		t.Errorf("DELETE без media-области = %d, want 403", rec.Code)
	}
}

func TestAgentDeleteQueryNoSlash(t *testing.T) {
	eng, _ := newThemeEngine(t)
	raw := agentTestKey(t, eng, KeyPolicy{Pages: "rw", News: "rw"})
	if err := eng.store.WritePage("pages/about.md", []byte("# О сервисе"), &PageMeta{Title: "О сервисе"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.WritePage("news/updates/post.md", []byte("# Пост"), &PageMeta{Title: "Пост"}); err != nil {
		t.Fatal(err)
	}
	api := eng.AgentAPI()
	do := func(url string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("DELETE", url, nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("/pages?path=pages/about.md"); rec.Code != http.StatusOK {
		t.Errorf("DELETE /pages?path= без слэша = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := eng.store.ReadPage("pages/about.md"); err == nil {
		t.Error("страница не удалена")
	}
	if rec := do("/news?path=news/updates/post.md"); rec.Code != http.StatusOK {
		t.Errorf("DELETE /news?path= без слэша = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAgentUnifiedRead(t *testing.T) {
	eng, _ := newThemeEngine(t)
	raw := agentTestKey(t, eng, KeyPolicy{Pages: "rw"})
	if err := eng.store.WritePage("pages/about.md", []byte("# О сервисе"), &PageMeta{Title: "О сервисе"}); err != nil {
		t.Fatal(err)
	}
	api := eng.AgentAPI()
	req := httptest.NewRequest("GET", "/pages/pages/about", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unified GET = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path     string   `json:"path"`
		URL      string   `json:"url"`
		Markdown string   `json:"markdown"`
		Meta     PageMeta `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Path != "pages/about.md" || resp.URL != "/pages/about" || !strings.Contains(resp.Markdown, "О сервисе") || resp.Meta.Title != "О сервисе" {
		t.Errorf("unified read: %+v", resp)
	}
	// регрессия: .md — сырое содержимое
	req = httptest.NewRequest("GET", "/pages/pages/about.md", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rec = httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	var rawResp struct {
		Content string `json:"content"`
		Type    string `json:"type"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rawResp)
	if rawResp.Type != "md" || rawResp.Content == "" {
		t.Errorf("сырой GET .md изменил контракт: %+v", rawResp)
	}
}

// --- helpers ---

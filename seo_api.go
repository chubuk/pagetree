package pagetree

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// decodeJSONBody — общий декодер с body-cap: переполнение лимита → 413
// (MaxBytesError), остальное → 400. Возвращает false, если ответ уже отправлен.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			jsonError(w, fmt.Sprintf("тело запроса превышает лимит %d байт", mbe.Limit), http.StatusRequestEntityTooLarge)
		} else {
			jsonError(w, "невалидный JSON-запрос", http.StatusBadRequest)
		}
		return false
	}
	return true
}

// --- SEO-файлы (robots.txt / llms.txt): общие хендлеры админ-API и Agent API ---

func (e *Engine) seoListHandler(w http.ResponseWriter, r *http.Request) {
	files := make([]map[string]string, 0, 2)
	for _, name := range []string{"robots.txt", "llms.txt"} {
		content, source, err := e.readSEOFile(name)
		if err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		files = append(files, map[string]string{"name": name, "content": string(content), "source": source})
	}
	jsonOK(w, map[string]any{"files": files})
}

func (e *Engine) seoFileHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validSEOFile(name) {
		jsonError(w, "имя не в allowlist (robots.txt, llms.txt)", http.StatusBadRequest)
		return
	}
	content, source, err := e.readSEOFile(name)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]string{"name": name, "content": string(content), "source": source})
}

func (e *Engine) seoSaveHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validSEOFile(name) {
		jsonError(w, "имя не в allowlist (robots.txt, llms.txt)", http.StatusBadRequest)
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if !decodeJSONBody(w, r, &req, seoPutLimit) {
		return
	}
	if err := e.writeSEOFile(name, []byte(req.Content)); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "name": name, "source": "file"})
}

func (e *Engine) seoResetHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validSEOFile(name) {
		jsonError(w, "имя не в allowlist (robots.txt, llms.txt)", http.StatusBadRequest)
		return
	}
	if err := e.deleteSEOFile(name); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// источник после сброса: дефолт (robots) / сгенерированный (llms)
	source := "generated"
	if name == "robots.txt" {
		source = "default"
	}
	jsonOK(w, map[string]any{"ok": true, "name": name, "source": source})
}

// seoPutLimit — лимит тела PUT seo-файла (robots/llms — маленькие тексты).
const seoPutLimit int64 = 1 << 20

// --- Admin SEO API (consumer вешает super-admin auth) ---

// SeoAPI — GET / (оба файла), GET/PUT/DELETE /{name}. Имя из allowlist.
func (e *Engine) seoAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", e.seoListHandler)
	mux.HandleFunc("GET /{name}", e.seoFileHandler)
	mux.HandleFunc("PUT /{name}", e.seoSaveHandler)
	mux.HandleFunc("DELETE /{name}", e.seoResetHandler)
	return mux
}

package pagetree

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// contextKey for authenticated API key.
type contextKey int

const apiKeyContextKey contextKey = 0

// KeyFromContext returns the authenticated API key from request context.
func KeyFromContext(ctx context.Context) *APIKey {
	k, _ := ctx.Value(apiKeyContextKey).(*APIKey)
	return k
}

// KeyAuthMW returns middleware that authenticates Bearer ptk_* tokens.
// Fail-closed: no key, revoked, expired, or bad policy → 401/403.
func (e *Engine) KeyAuthMW(resource string, write bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") {
				http.Error(w, `{"error":"отсутствует bearer token"}`, http.StatusUnauthorized)
				return
			}
			rawKey := strings.TrimPrefix(auth, "Bearer ")
			key, err := e.keystore.Authenticate(rawKey)
			if err != nil {
				http.Error(w, `{"error":"невалидный или отозванный ключ"}`, http.StatusUnauthorized)
				return
			}
			// Policy check
			if !CheckPolicy(key.Policy, resource, write) {
				http.Error(w, `{"error":"недостаточно прав"}`, http.StatusForbidden)
				return
			}
			// Rate limit per key (upload — отдельный строгий баucket)
			class := "default"
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload") {
				class = "upload"
			}
			if !e.limiter.allow(key.ID, class) {
				http.Error(w, `{"error":"превышен лимит запросов"}`, http.StatusTooManyRequests)
				return
			}
			// Touch for audit
			e.keystore.TouchKey(key.ID)
			// Inject key into context
			ctx := context.WithValue(r.Context(), apiKeyContextKey, key)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// KeyAuthMWPath — как KeyAuthMW, но resource определяется префиксом пути
// (pages|news — для секций: pages/… → pages, news/… → news). Неизвестный
// префикс → 403 до проверки политики. После авторизации применяется
// path-скоуп ключа.
func (e *Engine) KeyAuthMWPath(write bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			secPath := r.URL.Query().Get("path")
			if secPath == "" {
				secPath = r.PathValue("path")
			}
			secPath = strings.Trim(secPath, "/")
			first := secPath
			if i := strings.IndexByte(secPath, '/'); i >= 0 {
				first = secPath[:i]
			}
			if first != "pages" && first != "news" {
				http.Error(w, `{"error":"секции живут только под pages/ или news/"}`, http.StatusForbidden)
				return
			}
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") {
				http.Error(w, `{"error":"отсутствует bearer token"}`, http.StatusUnauthorized)
				return
			}
			key, err := e.keystore.Authenticate(strings.TrimPrefix(auth, "Bearer "))
			if err != nil {
				http.Error(w, `{"error":"невалидный или отозванный ключ"}`, http.StatusUnauthorized)
				return
			}
			if !CheckPolicy(key.Policy, first, write) {
				http.Error(w, `{"error":"недостаточно прав"}`, http.StatusForbidden)
				return
			}
			if !PathAllowed(key.Policy, secPath) {
				http.Error(w, fmt.Sprintf(`{"error":"путь %q вне разрешённых префиксов ключа"}`, secPath), http.StatusForbidden)
				return
			}
			if !e.limiter.allow(key.ID, "default") {
				http.Error(w, `{"error":"превышен лимит запросов"}`, http.StatusTooManyRequests)
				return
			}
			e.keystore.TouchKey(key.ID)
			ctx := context.WithValue(r.Context(), apiKeyContextKey, key)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

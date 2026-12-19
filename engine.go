// Package pagetree — embeddable file-based markdown page/news engine.
// Pages and news are .md files with sidecar .meta.json; URL = directory nesting.
package pagetree

import (
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"time"
)

// Renderer — pluggable md→HTML converter (consumer supplies, e.g. gomarkdown).
type Renderer interface {
	Render(md []byte) ([]byte, error)
}

// Config for Engine construction.
type Config struct {
	Root      string       // content root: pages/, news/, media/
	DataDir   string       // service data (keys.json, robots.txt) — outside web root
	SiteURL   string       // absolute base URL "https://site.ru" for OG/JSON-LD/sitemap
	SiteName  string       // brand shown in the public header/footer (default: SiteURL host)
	Renderer  Renderer     // md→HTML
	BaseURL   string       // mount prefix, e.g. "" or "/site"
	Log       *slog.Logger // optional, nil → no-op
	FS        fs.FS        // optional asset override (embed.FS default)
	MasterKey []byte       // AES-256 key for keys.json encryption (nil = no encryption)
	PrevKey   []byte       // previous master key (for rotation)
}

// Engine holds all state; no globals.
type Engine struct {
	cfg      Config
	store    *Store
	keystore *KeyStore
	limiter  *rateLimiter
	theme    *theme
	log      *slog.Logger

	menuMu   sync.Mutex
	menuData menuData
	menuAt   time.Time

	// SEO-кеш (sitemap.xml + llms.txt): пересборка по инвалидации или TTL.
	seoMu      sync.Mutex
	seoSitemap []byte
	seoLlms    []byte
	seoAt      time.Time
}

// New validates config and builds the engine.
func New(cfg Config) (*Engine, error) {
	if cfg.Root == "" {
		return nil, fmt.Errorf("pagetree: Config.Root is required")
	}
	if cfg.Renderer == nil {
		return nil, fmt.Errorf("pagetree: Config.Renderer is required")
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil)) //nolint:staticcheck // no-op fallback
	}
	s, err := NewStore(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("pagetree: store: %w", err)
	}
	th, err := newTheme(filepath.Join(cfg.Root, "theme"), log)
	if err != nil {
		return nil, fmt.Errorf("pagetree: theme: %w", err)
	}
	var ks *KeyStore
	if cfg.DataDir != "" {
		ks, err = NewKeyStore(cfg.DataDir, cfg.MasterKey, cfg.PrevKey)
		if err != nil {
			return nil, fmt.Errorf("pagetree: keystore: %w", err)
		}
	}
	eng := &Engine{cfg: cfg, store: s, theme: th, keystore: ks, limiter: newRateLimiter(), log: log}
	s.SetOnChange(eng.invalidateSEO)
	return eng, nil
}

// PageHandler — GET /pages/{path...} (public).
func (e *Engine) PageHandler() http.Handler { return e.pageHandler() }

// HomeHandler — GET /{$} renders content/pages/index.md as the site home.
func (e *Engine) HomeHandler() http.Handler { return e.homeHandler() }

// NewsHandler — GET /news/{...}, blog, listings (public).
func (e *Engine) NewsHandler() http.Handler { return e.newsHandler() }

// MenuHandler — GET /api/content/menu (public JSON).
func (e *Engine) MenuHandler() http.Handler { return e.menuHandler() }

// MediaHandler — GET /media/{path...}, *_media/ (public).
func (e *Engine) MediaHandler() http.Handler { return e.mediaHandler() }

// SitemapHandler — GET /sitemap.xml: все опубликованные страницы и новости
// (draft и noindex исключены), кеш в памяти с инвалидацией при записи.
func (e *Engine) SitemapHandler() http.Handler { return e.sitemapHandler() }

// RobotsHandler — GET /robots.txt: файл из DataDir/robots.txt или дефолт.
func (e *Engine) RobotsHandler() http.Handler { return e.robotsHandler() }

// LlmsHandler — GET /llms.txt: markdown-оглавление сайта (llms.txt v2).
func (e *Engine) LlmsHandler() http.Handler { return e.llmsHandler() }

// ThemeHandler — GET /theme/assets/{path...} (public, theme CSS/images).
func (e *Engine) ThemeHandler() http.Handler { return e.themeAssetHandler() }

// ThemeAPI — theme file editor. Consumer MUST wrap with super-admin auth.
func (e *Engine) ThemeAPI() http.Handler { return e.themeAPI() }

// ContentAPI — CRUD md/json + upload. Consumer wraps with auth middleware.
func (e *Engine) ContentAPI() http.Handler { return e.contentAPI() }

// AgentAPI — same content API under module-owned Bearer key auth.
func (e *Engine) AgentAPI() http.Handler { return e.agentAPI() }

// KeysAPI — AI-key management. Consumer wraps with auth middleware.
func (e *Engine) KeysAPI() http.Handler { return e.keysAPI() }

// SeoAPI — robots.txt/llms.txt file editor (allowlist). Consumer wraps with
// super-admin auth (site-level files).
func (e *Engine) SeoAPI() http.Handler { return e.seoAPI() }

// AdminUIHandler — Vditor UI shell (static, no secrets).
func (e *Engine) AdminUIHandler() http.Handler { return e.adminUIHandler() }

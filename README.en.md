# PageTree

[Русский](README.md) | [English](README.en.md)

File-based markdown page/news engine for Go. Pages are `.md` files with sidecar `.json` metadata; URL = directory nesting. No database — files are the source of truth.

## Quick start

```go
package main

import (
    "net/http"
    "github.com/chubuk/pagetree"
)

func main() {
    engine, _ := pagetree.New(pagetree.Config{
        Root:     "./content",   // pages/, news/, media/
        DataDir:  "./data",      // keys.json, robots.txt
        SiteURL:  "https://site.ru",
        SiteName: "MCP IS",      // brand in the site header/footer (default: SiteURL host)
        Renderer: myMDRenderer,  // any pagetree.Renderer implementation
    })

    // Public routes — no auth
    http.Handle("GET /pages/", engine.PageHandler())
    http.Handle("GET /news/", engine.NewsHandler())
    http.Handle("GET /media/", engine.MediaHandler())
    http.Handle("GET /theme/assets/", engine.ThemeHandler()) // theme CSS/images
    http.Handle("GET /api/content/menu", engine.MenuHandler())

    // Admin — wrap with your auth middleware
    http.Handle("/api/admin/content/", myAuthMW(engine.ContentAPI()))
    http.Handle("/api/admin/content/keys/", myAuthMW(engine.KeysAPI()))
    // Theme editor — super-admin ONLY (templates are trusted HTML)
    http.Handle("/api/admin/theme/", superAdminMW(http.StripPrefix("/api/admin/theme", engine.ThemeAPI())))
    http.Handle("/content/admin/", engine.AdminUIHandler())

    // Agent API — REST (Bearer ptk_*)
    http.Handle("/api/agent/v1/", engine.AgentAPI())

    // Agent API — MCP (JSON-RPC 2.0, Bearer ptk_*)
    http.Handle("/api/agent/mcp", engine.AgentMCPHandler())

    http.ListenAndServe(":8080", nil)
}
```

## Two APIs for agents

| | REST (`/api/agent/v1/`) | MCP (`/api/agent/mcp`) |
|---|---|---|
| Protocol | HTTP + JSON | JSON-RPC 2.0 (Streamable HTTP) |
| Clients | curl, fetch, LangChain | Claude Desktop, MiMoCode, Cursor |
| Discovery | By documentation | `tools/list` (automatic) |
| Format | URL+method = operation | `tools/call` with tool name |

Both APIs work in parallel with the same authorization (Bearer `ptk_*`) and the same permissions (policy per key).

## Content structure

```
content/
  pages/
    about.md              → /pages/about
    about.json            # metadata
    about_media/          # page images
      photo.jpg
    docs/
      install.md          → /pages/docs/install
      install.json
      section.json        # folder metadata (title, menu_title, order, menu)
  news/
    releases/
      v1.2.md             → /news/releases/v1.2
      v1.2.json           # {date: "2026-11-01", ...}
  media/                  # shared images
```

## Sidecar JSON

```json
{
  "title": "About us",
  "menu_title": "About",
  "menu": true,
  "order": 20,
  "date": "2026-11-01",
  "modified": "2026-11-14",
  "draft": false,
  "layout": "landing",
  "seo": {
    "meta_title": "About us — Company N",
    "meta_description": "Brief description",
    "robots": "index, follow",
    "og_image": "/media/og-about.jpg",
    "canonical": "https://site/pages/about"
  }
}
```

`layout` (optional) selects a theme layout `layouts/<layout>.html`; falls back to `layouts/page.html`.

See [docs/CONTENT.md](docs/CONTENT.md) (Russian)

## Design templates (theme)

The look of pages is defined by files in `content/theme/` (when absent, the built-in default theme is used). Engine: stdlib `html/template`, compiled once and recompiled on file change — no restart.

```
content/theme/
  layouts/
    layout-head.html   # top of the shell: <head>, theme styles
    layout-foot.html   # bottom of the shell
    page.html          # article:  {{template "layouts/layout-head" .}} … {{template "layouts/layout-foot" .}}
    list.html          # listings (pages/news), branches on .IsBlog
    404.html  500.html
  partials/
    breadcrumbs.html  pagination.html
  assets/css/
    tokens.css         # :root (light) + @media(dark) + [data-theme=dark] — SINGLE source. No element rules
    shell.css          # admin shell: header/nav/buttons (shared by pagetree admin and SPA)
    main.css           # public content: body/.content/.breadcrumbs/.items/.pagination
```

Rules:
- template name = path without `.html` (`layouts/page`, `partials/breadcrumbs`); names must be unique;
- colours/shadows/radii are tokens in `assets/css/tokens.css` (`:root` + `prefers-color-scheme: dark` + `[data-theme="dark"]` for a manual choice) — editing a token restyles both the site and the admin UI;
- theme switch `Auto / Light / Dark` — site footer, mcp-is SPA footer, pagetree admin header (next to “Log out”); the choice is stored in `localStorage("theme")`, `Auto` follows the system scheme;
- `main.css` is loaded by public pages only, `shell.css` by admin pages;
- templates auto-escape; no filesystem/env/process access (fixed FuncMap allowlist);
- the public site header/nav is built from the menu (`/api/content/menu`, 15s cache): items with `menu:true`, label = `menu_title` (fallback `title`), one "Блог" link → `/news/`, overflow "Ещё ▾" when >6 items;
- custom page: `layouts/<layout>.html` + `"layout": "<layout>"` in the sidecar;
- assets are served at `/theme/assets/…` (`engine.ThemeHandler()`), extensions from an allowlist (`css`, images, fonts).

Theme editor (`/content/admin/theme.html`, "Design" tab): file list, `.html`/`.css` editor, Save (template is validated **before** writing — invalid → `400`, file not written), Restore default, iframe preview. Writes go through `engine.ThemeAPI()` — you **must** wrap it with super-admin middleware; agent keys (`ptk_*`) cannot access it.

## AI keys (agent access)

```go
key, raw, _ := engine.KeyStore().GenerateKey("agent", pagetree.KeyPolicy{
    Pages: "rw", News: "r", Media: "w", Seo: "r",
    Paths: []string{"pages/blog/", "news/"}, // optional: path scope, empty = unrestricted
})
// raw = "ptk_live_<64hex>" — save it, can't retrieve later
```

Format: `ptk_live_<64hex>`. Stored as SHA-256 hash. Optional AES-256-GCM encryption of `keys.json`. Policy (scope + path scope) is checked on every REST and MCP call; scopes: `pages`/`news`/`media`/`seo` × `r`/`rw`/`w`/`none` (empty ≡ `none`; legacy keys without `seo` stay valid and cannot access SEO files); rate limit — 10 req/s per key (burst 30), uploads — 20/min (burst 20). Key management lives on the "Ключи и доступы" page in the admin UI (`/content/admin/keys.html`, menu item after "Страницы"): create/revoke, REST/MCP endpoint URLs, ready-made configs for 10 MCP clients (Claude Desktop, Cursor, VS Code, etc.) and `.env` export. See [docs/SECURITY.md](docs/SECURITY.md) (Russian)

## MCP tools (18 operations)

| Tool | Description | Scope |
|---|---|---|
| `list_pages` / `get_page` | Read pages | pages:r |
| `save_page` / `delete_page` / `rename_page` | Write pages | pages:w |
| `list_news` / `get_news` | Read news | news:r |
| `save_news` / `delete_news` | Write news | news:w |
| `list_media` / `upload_media` / `delete_media` | Images | media:r / media:w |
| `get_menu` | Site menu | pages:r |
| `get_section` / `save_section` | Sections (`section.json`): read/write | pages or news — by `path` prefix |
| `get_seo_file` / `save_seo_file` / `reset_seo_file` | SEO files robots.txt / llms.txt (DataDir override) | seo:r / seo:w |

See [docs/en/MCP.md](docs/en/MCP.md), [docs/mcp-pagetree.md](docs/mcp-pagetree.md) (Russian)

## SEO

Auto-generated `<head>`: title, description, robots, canonical, Open Graph, Twitter Card, JSON-LD (Article + BreadcrumbList), `<link rel="alternate" type="text/markdown">` (points to public raw markdown: `/pages/<path>.md`, `/news/<path>.md`, home — `/pages/index.md`). Plus `sitemap.xml`, `llms.txt` (DataDir override), `robots.txt` (default or override). SEO files editor — `/content/admin/seo.html` (Admin SEO API `/api/admin/content/seo/`, super_admin only) and Agent API/MCP (`/api/agent/v1/seo/{name}`, `*_seo_file` tools). See [docs/SEO.md](docs/SEO.md) (Russian)

## Security

- Path guard: `filepath.Clean` + prefix check + symlink
- Upload allowlist: `jpg/jpeg/png/webp/gif` (no HTML/SVG — prevents stored XSS)
- HTML sanitizer: tag/attribute allowlist, scheme allowlist for src/href
- Keys: `crypto/subtle.ConstantTimeCompare`, SHA-256 hash-then-store; policy (scope + path scope) and per-key rate limit checked on every call

## Documentation

| File | Content |
|---|---|
| [docs/MCP.md](docs/en/MCP.md) | MCP endpoint (JSON-RPC 2.0) |
| [docs/mcp-pagetree.md](docs/mcp-pagetree.md) | Full MCP API: all 18 tools, policy, examples (Russian) |
| [docs/API.md](docs/API.md) | REST API overview (Russian) |
| [docs/api-pagetree.md](docs/api-pagetree.md) | Full REST API: Agent/Admin/Keys/SEO, limits, errors (Russian) |
| [docs/CONTENT.md](docs/CONTENT.md) | Content format (Russian) |
| [docs/SECURITY.md](docs/SECURITY.md) | Security model (Russian) |
| [docs/SEO.md](docs/SEO.md) | SEO package (Russian) |

## Tests

```bash
go test ./...    # 96 tests
go vet ./...
```

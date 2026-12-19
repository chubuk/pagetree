# PageTree

[Русский](README.md) | [English](README.en.md)

Файловый движок markdown-страниц и новостей для Go. Страницы — `.md` файлы с sidecar `.json`; URL = вложенность папок. Без БД — файлы являются источником истины.

## Быстрый старт

```go
package main

import (
    "net/http"
    "github.com/chubuk/pagetree"
)

func main() {
    engine, _ := pagetree.New(pagetree.Config{
        Root:     "./content",   // pages/, news/, media/
        DataDir:  "./data",      // keys.json, robots.txt, llms.txt (SEO-override)
        SiteURL:  "https://site.ru",
        SiteName: "MCP IS",      // бренд в шапке/подвале сайта (по умолчанию — хост SiteURL)
        Renderer: myMDRenderer,  // любая реализация pagetree.Renderer
    })

    // Публичные маршруты — без авторизации
    http.Handle("GET /pages/", engine.PageHandler())
    http.Handle("GET /news/", engine.NewsHandler())
    http.Handle("GET /media/", engine.MediaHandler())
    http.Handle("GET /theme/assets/", engine.ThemeHandler()) // CSS/картинки темы
    http.Handle("GET /api/content/menu", engine.MenuHandler())

    // Панель управления — обернуть своей auth middleware
    http.Handle("/api/admin/content/", myAuthMW(engine.ContentAPI()))
    http.Handle("/api/admin/content/keys/", myAuthMW(engine.KeysAPI()))
    // Редактор темы — ТОЛЬКО super-admin (шаблоны = доверенный HTML)
    http.Handle("/api/admin/theme/", superAdminMW(http.StripPrefix("/api/admin/theme", engine.ThemeAPI())))
    http.Handle("/content/admin/", engine.AdminUIHandler())

    // Agent API — REST (Bearer ptk_*)
    http.Handle("/api/agent/v1/", engine.AgentAPI())

    // Agent API — MCP (JSON-RPC 2.0, Bearer ptk_*)
    http.Handle("/api/agent/mcp", engine.AgentMCPHandler())

    http.ListenAndServe(":8080", nil)
}
```

## Два API для агентов

| | REST (`/api/agent/v1/`) | MCP (`/api/agent/mcp`) |
|---|---|---|
| Протокол | HTTP + JSON | JSON-RPC 2.0 (Streamable HTTP) |
| Клиенты | curl, fetch, LangChain | Claude Desktop, MiMoCode, Cursor |
| Обнаружение операций | По документации | `tools/list` (автоматически) |
| Формат | URL+метод = операция | `tools/call` с именем тула |

Оба API работают параллельно с одинаковой авторизацией (Bearer `ptk_*`) и одинаковыми правами (policy per key).

## Структура контента

```
content/
  pages/
    about.md              → /pages/about
    about.json            # метаданные
    about_media/          # картинки страницы
      photo.jpg
    docs/
      install.md          → /pages/docs/install
      install.json
      section.json        # метаданные папки (title, menu_title, order, menu)
  news/
    releases/
      v1.2.md             → /news/releases/v1.2
      v1.2.json           # {date: "2026-11-01", ...}
  media/                  # общие картинки
```

## Sidecar JSON

```json
{
  "title": "О нас",
  "menu_title": "О нас",
  "menu": true,
  "order": 20,
  "date": "2026-11-01",
  "modified": "2026-11-14",
  "draft": false,
  "layout": "landing",
  "seo": {
    "meta_title": "О нас — компания N",
    "meta_description": "Краткое описание",
    "robots": "index, follow",
    "og_image": "/media/og-about.jpg",
    "canonical": "https://site/pages/about"
  }
}
```

Подробнее: [docs/CONTENT.md](docs/CONTENT.md)

Поле `layout` выбирает макет из темы (см. ниже); при отсутствии — `layouts/page`.

## Шаблоны дизайна (тема)

Дизайн страниц задаётся файлами темы в `content/theme/` (если каталога нет — встроенная тема по умолчанию). Движок — стандартный `html/template`, компилируется один раз и пере-собирается при изменении файлов (без рестарта).

```
content/theme/
  layouts/
    layout-head.html   # верх каркаса: <head>, стили темы
    layout-foot.html   # низ каркаса
    page.html          # статья:  {{template "layouts/layout-head" .}} … {{template "layouts/layout-foot" .}}
    list.html          # листинги (страницы/новости), ветвление по .IsBlog
    404.html  500.html
  partials/
    breadcrumbs.html  pagination.html
  assets/css/
    tokens.css         # :root (свет) + @media(dark) + [data-theme=dark] — ЕДИНЫЙ источник. Без element-правил
    shell.css          # каркас панели управления: header/nav/кнопки (общий для панели управления pagetree и SPA)
    main.css           # публичный контент: body/.content/.breadcrumbs/.items/.pagination
```

Правила:
- имя шаблона = путь без `.html` (`layouts/page`, `partials/breadcrumbs`); имена уникальны;
- цвета/тени/радиусы — токены в `assets/css/tokens.css` (`:root` + `prefers-color-scheme: dark` + `[data-theme="dark"]` для ручного выбора); правка токена меняет и сайт, и панель управления;
- переключатель темы `Авто / Светлая / Тёмная` — в подвале сайта, в подвале SPA mcp-is и в шапке панели управления pagetree (рядом с «Выйти»); выбор хранится в `localStorage("theme")`, `Авто` следует системной схеме;
- `main.css` грузят только публичные страницы, `shell.css` — панели управления (см. `layout-head.html` и admin-страницы);
- шаблоны экранируются автоматически; произвольный код/файлы/среда недоступны;
- шапка/навигация публичного сайта строятся из меню (`/api/content/menu`, кэш 15 с): пункты с `menu:true`, подпись — `menu_title` (иначе `title`), один пункт «Блог» → `/news/`, при >6 пунктах — выпадающее «Ещё ▾»;
- своя страница: `layouts/<layout>.html` + `"layout": "<layout>"` в sidecar;
- ассеты отдаются с `/theme/assets/…` (`engine.ThemeHandler()`), расширения — из allowlist (`css`, изображения, шрифты).

Редактирование из панели управления (`/content/admin/theme.html`, вкладка «Дизайн»): список файлов темы, редактор `.html`/`.css`, «Сохранить» (шаблон валидируется **до** записи — не компилируется → `400` и файл не пишется), «Восстановить дефолт» (копирует встроенную тему на диск), предпросмотр в iframe. Запись идёт через `engine.ThemeAPI()` — **обязательно** оберните её super-admin middleware; agent-ключам `ptk_*` этот API недоступен.

## AI-ключи (доступ агентов)

```go
key, raw, _ := engine.KeyStore().GenerateKey("agent", pagetree.KeyPolicy{
    Pages: "rw", News: "r", Media: "w", Seo: "r",
    Paths: []string{"pages/blog/", "news/"}, // опционально: path-скоуп, пусто = всё
})
// raw = "ptk_live_<64hex>" — сохраните, повторно получить нельзя
```

Формат: `ptk_live_<64hex>`. Хранится как SHA-256 хэш. Опционально AES-256-GCM шифрование `keys.json`. Политика (scope + path-скоуп) проверяется на каждый вызов REST и MCP; scope: `pages`/`news`/`media`/`seo` × `r`/`rw`/`w`/`none` (пусто ≡ `none`, старые ключи без `seo` валидны и к SEO-файлам не допускаются); лимит — 10 req/s на ключ (burst 30), загрузки — 20/min (burst 20). Управление ключами — страница «Ключи и доступы» в панели управления (`/content/admin/keys.html`, пункт меню после «Страницы»): создание/отзыв, адреса REST/MCP, готовые конфиги 10 MCP-клиентов (Claude Desktop, Cursor, VS Code и др.) и экспорт `.env`. Подробнее: [docs/SECURITY.md](docs/SECURITY.md)

## MCP-тулы (18 операций)

| Инструмент | Описание | Scope |
|---|---|---|
| `list_pages` / `get_page` | Чтение страниц | pages:r |
| `save_page` / `delete_page` / `rename_page` | Запись страниц | pages:w |
| `list_news` / `get_news` | Чтение новостей | news:r |
| `save_news` / `delete_news` | Запись новостей | news:w |
| `list_media` / `upload_media` / `delete_media` | Картинки | media:r / media:w |
| `get_menu` | Меню сайта | pages:r |
| `get_section` / `save_section` | Секции (`section.json`): чтение/запись | pages или news — по префиксу `path` |
| `get_seo_file` / `save_seo_file` / `reset_seo_file` | SEO-файлы robots.txt / llms.txt (override в DataDir) | seo:r / seo:w |

Подробнее: [docs/MCP.md](docs/MCP.md), [docs/mcp-pagetree.md](docs/mcp-pagetree.md)

## SEO

Автоматически в `<head>`: title, description, robots, canonical, Open Graph, Twitter Card, JSON-LD (Article + BreadcrumbList), `<link rel="alternate" type="text/markdown">` (ведёт на публичный сырой markdown: `/pages/<path>.md`, `/news/<path>.md`, для главной — `/pages/index.md`). Плюс `sitemap.xml`, `llms.txt` (с override-файлом в DataDir), `robots.txt` (дефолт или override). Редактор SEO-файлов — `/content/admin/seo.html` (Admin SEO API `/api/admin/content/seo/`, только super_admin) и Agent API/MCP (`/api/agent/v1/seo/{name}`, инструменты `*_seo_file`). Подробнее: [docs/SEO.md](docs/SEO.md)

## Безопасность

- Path guard: `filepath.Clean` + prefix check + symlink
- Upload allowlist: `jpg/jpeg/png/webp/gif` (без HTML/SVG — предотвращает stored XSS)
- HTML sanitizer: allowlist тегов/атрибутов, scheme allowlist для src/href
- Ключи: `crypto/subtle.ConstantTimeCompare`, SHA-256 hash-then-store; policy (scope + path-скоуп) и per-key rate limit — на каждый вызов

## Документация

| Файл | Содержимое |
|---|---|
| [docs/API.md](docs/API.md) | REST API (краткий обзор) |
| [docs/api-pagetree.md](docs/api-pagetree.md) | Полный REST API (Agent/Admin/Keys/SEO, формы, лимиты, коды) |
| [docs/MCP.md](docs/MCP.md) | MCP-эндпоинт (JSON-RPC 2.0) |
| [docs/mcp-pagetree.md](docs/mcp-pagetree.md) | MCP API: все 18 инструментов, политика, примеры |
| [docs/CONTENT.md](docs/CONTENT.md) | Формат контента и жизненный цикл |
| [docs/SECURITY.md](docs/SECURITY.md) | Модель безопасности |
| [docs/SEO.md](docs/SEO.md) | SEO-пакет |

## Тесты

```bash
go test ./...    # 96 тестов
go vet ./...
```

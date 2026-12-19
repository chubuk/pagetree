# Безопасность PageTree

[Русский](SECURITY.md)

## Модель угроз

Основные векторы для файлового контент-движка:
1. Path traversal (выход за пределы content/)
2. Stored XSS (загрузка исполняемых файлов)
3. Утечка ключей агентов
4. Несанкционированная запись контента

## Защита

### Path guard
Каждый путь проходит через `guard()`:
- `filepath.Clean` — нормализация
- Проверка префикса `content/`
- `filepath.EvalSymlinks` — обход symlink-escape

### Upload allowlist
Только `jpg/jpeg/png/webp/gif`. Имена санитизируются: `[a-z0-9._-]`, lowercase, без `..`.
HTML/SVG запрещены — `x.html`/`x.svg` исполнялись бы на origin приложения.

### HTML sanitizer (при рендере)
Allowlist тегов: `p, br, em, strong, i, b, ul, ol, li, blockquote, code, pre, h1-h6, table*, a, img, hr, span, div, figure, figcaption`

Allowlist атрибутов:
- `a`: href, title
- `img`: src, width, height, alt, align

Scheme allowlist для src/href: `https`, `http`, root-relative `/`, relative. Запрещены: `javascript:`, `data:`, `vbscript:`, `//` (protocol-relative).

Всё остальное вырезается, включая `on*` обработчики.

### Тема дизайна (запись)

`ThemeAPI` (`/api/admin/theme/`) пишет `.html`/`.css` в `content/theme/`. Доступ — **только super_admin** (обёртка `jwtMW(superAdminMW(...))`). Agent-ключам `ptk_*` маршруты темы не смонтированы. Шаблон компилируется **до** записи (ошибка → `400`, файл не пишется). Шаблоны не имеют доступа к ФС/env/процессам (только allowlist FuncMap), контент экранируется автоматически.

### AI-ключи

**Hash-then-store:** raw-ключ `ptk_live_<64hex>` (32 rand bytes → hex), в файле хранится только SHA-256 hex. Сверка — `crypto/subtle.ConstantTimeCompare`.

**Опциональное шифрование:** `keys.json` шифруется AES-256-GCM (`NewGCMWithRandomNonce`) при заданном `PAGETREE_MASTER_KEY` (32 байта). Ротация: `PAGETREE_MASTER_KEY_PREVIOUS` для decrypt старого файла.

**Жизненный цикл:** create (raw один раз) → update (имя/policy) → revoke → delete.

**Policy per key:** `pages`/`news`/`media`/`seo` × `r`/`rw`/`w`/`none` + опциональный path-скоуп `paths` (список префиксов путей, пусто = всё). Проверка на каждый вызов — и в REST, и в MCP. Пустое значение ≡ `none`; старые ключи без поля `seo` остаются валидными, но к SEO-файлам не допускаются (fail-closed). Для `get_section`/`save_section` ресурс определяется префиксом пути (`pages`/`news`, иное → `403`), path-скоуп `paths` применяется и к REST-секциям.

**Сужение скоупа файловых операций:** `DeletePage`/`RenamePage` требуют суффикс `.md` — ключ с `pages:rw`/`news:rw` не может удалить/переместить `section.json`, файлы темы или произвольные файлы. Ошибки `os.Remove` существующего файла больше не проглатываются (честная ошибка вместо молчаливого `ok:true`); отсутствующий файл — идемпотентный успех.

### SEO-файлы (запись)

`SeoAPI` (`/api/admin/content/seo/`) — только **super_admin** (обёртка `jwtMW(superAdminMW(...))`); Agent API/MCP — по области `seo` (fail-closed). Имя файла — жёсткий allowlist `{robots.txt, llms.txt}`, путь строится через guard `DataDir` (запись atomic, `0644`). Без файла robots.txt отдаётся встроенный дефолт, llms.txt генерируется из контента; «сброс» = удаление override-файла.

### Rate limiting
- In-app token bucket per ключ (REST и MCP): 10 req/s (burst 30); загрузка файлов — 20/min (burst 20)
- Превышение: REST → 429, MCP → ошибка тула «превышен лимит запросов»
- Body caps: Agent REST JSON (PUT pages/news/section/seo) — 2 МБ, Admin SEO API — 1 МБ (переполнение → `413`); `/upload` — 20 МБ (свой multipart-лимит), MCP — 32 МБ body / 20 МБ decoded

### Fail-closed
Без мастер-ключа при зашифрованном файле — отказ, не пустой store. Без Bearer-токена — 401. Невалидный policy scope — 403.

## Файлы

| Файл | Perms | Расположение |
|---|---|---|
| `keys.json` | 0600 | `DataDir` (вне web-root) |
| `robots.txt`, `llms.txt` (override) | 0644 | `DataDir` (allowlist имён) |
| `*.md`, `*.json` | 0644 | `content/` |
| `media/*` | 0644 | `content/media/` |

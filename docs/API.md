# REST API PageTree

[Русский](API.md)

## Публичные маршруты (без авторизации)

### GET /pages/{path...}
Страница (draft → 404). Если путь указывает на файл в `_media/`/`media/` — отдаёт байты.

### GET /pages/{path}.md
Сырой markdown страницы (`text/markdown; charset=utf-8`, кеш 60 с) — цель `<link rel="alternate" type="text/markdown">`. Главная — `/pages/index.md`. Draft/отсутствующий файл → 404. У листингов alternate-ссылки нет.

### GET /news/{path...}
Новость. `/news/` — блог-лента (date DESC, `?page=N`). `/news/{section}/` — листинг раздела.

### GET /news/{path}.md
Сырой markdown новости (`text/markdown; charset=utf-8`); draft/отсутствующий файл → 404.

### GET /media/{path...}
Статические файлы (картинки).

### GET /theme/assets/{path...}
Файлы темы: `tokens.css`, `shell.css`, `main.css`, изображения/шрифты. Allowlist расширений; `X-Content-Type-Options: nosniff`; `Cache-Control: public, max-age=0, must-revalidate` + `ETag` (304 при совпадении). Отдаётся из `content/theme/assets/`, при отсутствии файла — из встроенной темы.

### GET /api/content/menu
JSON меню:
```json
{
  "pages": [{"title": "О нас", "url": "/pages/about", "order": 10}],
  "news_sections": [{"title": "Релизы", "url": "/news/releases/", "order": 1, "count": 5}]
}
```

## Admin API (JWT + роль admin/super_admin)

### GET /api/admin/content/list?root=pages|news
Дерево файлов (md+json, сироты с пометкой).

### GET /api/admin/content/file?path=pages/about.md
Прочитать `.md` или `.json`.

### PUT /api/admin/content/page
Записать `{path, md, json}` атомарно (tmp+rename).

### PUT /api/admin/content/section
Сохранить `section.json` каталога: `{path, json}`.

### POST /api/admin/content/rename
`{old_path, new_path}` — переименовать тройку. Только `.md`-страницы/новости.

### POST /api/admin/content/upload
multipart: `file` + `dir`. Allowlist: jpg/jpeg/png/webp/gif.

### GET /api/admin/content/media?path=media
Список файлов (name, url, size, mtime).

### DELETE /api/admin/content/media?path=media/photo.jpg
Удалить файл (path берётся из `?path=` или сегмента URL).

### POST /api/admin/content/media/rename
`{old_path, new_path}`.

Удаление и переименование страниц требуют суффикс `.md`; существующий файл, который не удалось удалить, теперь возвращает ошибку (раньше молча `ok:true`), отсутствующий — идемпотентный `ok:true`.

## Admin SEO API (JWT + super_admin)

Редактор SEO-файлов: `/content/admin/seo.html` (страница в панели управления, общий каркас UI доступен admin/super_admin, защита — серверный `superAdminMW`). Имя файла — жёсткий allowlist `{robots.txt, llms.txt}`; override-файлы пишутся в `DataDir` (0644), без файла robots.txt отдаётся встроенный дефолт (с `Sitemap:`), llms.txt генерируется из контента.

| Метод | Путь | Описание |
|---|---|---|
| GET | `/api/admin/content/seo/` | Оба файла: `{files:[{name, content, source}]}` |
| GET | `/api/admin/content/seo/{name}` | Один файл: `{name, content, source}` |
| PUT | `/api/admin/content/seo/{name}` | Сохранить override: `{content}` (тело до 1 МБ, переполнение → `413`) |
| DELETE | `/api/admin/content/seo/{name}` | Сбросить override |

`source`: `file` (override) / `default` (встроенный дефолт) / `generated` (сгенерированное оглавление). Публичные `/robots.txt` и `/llms.txt` отдаются с `Cache-Control: max-age=60`.

## Agent API (Bearer ptk_*)

REST-роуты на `/api/agent/v1/` — аналогичны admin API, но авторизация через Bearer-ключ с policy.

| Метод | Путь | Scope |
|---|---|---|
| GET | `/pages`, `/pages/{path}` | pages:r |
| PUT | `/pages/{path}` | pages:w |
| DELETE | `/pages/{path}` или `/pages?path=` | pages:w |
| GET | `/news`, `/news/{path}` | news:r |
| PUT | `/news/{path}` | news:w |
| DELETE | `/news/{path}` или `/news?path=` | news:w |
| POST | `/upload` | media:w |
| GET | `/menu` | pages:r |
| GET | `/section/{path}` | pages/news:r (по префиксу пути) |
| PUT | `/section/{path}` | pages/news:w (по префиксу пути) |
| GET | `/media?path=` | media:r |
| DELETE | `/media/{path}` или `/media?path=` | media:w |
| GET | `/seo`, `/seo/{name}` | seo:r |
| PUT | `/seo/{name}` | seo:w |
| DELETE | `/seo/{name}` | seo:w |

`GET /pages/{path}` и `/news/{path}` **без расширения** возвращают страницу целиком `{path, url, markdown, meta}` (1:1 с MCP `get_page`); с `.md`/`.json` — сырое содержимое файла. Секции живут только под `pages/` или `news/` — иное → `403`.

Scope ключа (`pages`/`news`/`media`/`seo` × `r`/`rw`/`w`/`none`; пусто ≡ `none`, старые ключи без `seo` валидны и к SEO-файлам не допускаются) проверяется на каждый запрос; дополнительно действует path-скоуп `paths` (префиксы путей) на `path`/`old_path`/`new_path`/`dir`/`filename`. Лимит: 10 req/s на ключ (burst 30), загрузки — 20/min (burst 20). JSON-тело Agent API — до 2 МБ (переполнение → `413`), `/upload` — свой лимит 20 МБ.

## Keys API (JWT + роль admin/super_admin)

UI управления ключами — страница `/content/admin/keys.html` (пункт меню «Ключи и доступы»): создание/редактирование/отзыв ключей, адреса REST/MCP, примеры конфигов MCP-клиентов и экспорт `.env`.

| Метод | Путь | Описание |
|---|---|---|
| GET | `/api/admin/content/keys` | Список ключей (без raw) |
| GET | `/api/admin/content/keys/client-types` | Шаблоны конфигов MCP-клиентов (статические, без БД) |
| POST | `/api/admin/content/keys` | Создать (raw показывается один раз) |
| GET | `/api/admin/content/keys/{id}` | Получить |
| PUT | `/api/admin/content/keys/{id}` | Обновить имя/policy (включая `paths`) |
| POST | `/api/admin/content/keys/{id}/revoke` | Отозвать (soft — запись остаётся) |
| DELETE | `/api/admin/content/keys/{id}` | Удалить безвозвратно |

## Коды ошибок

| Код | Значение |
|---|---|
| 400 | Неверные параметры |
| 401 | Нет/невалидный токен |
| 403 | Нет прав (policy) |
| 404 | Не найдено |
| 413 | Тело/файл слишком большой (>20MB загрузки; >2MB JSON Agent API; >1MB SEO API) |
| 429 | Превышен лимит запросов |
| 500 | Внутренняя ошибка |

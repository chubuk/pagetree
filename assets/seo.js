// PageTree admin — SEO files editor (robots.txt, llms.txt).
'use strict';

const API = '/api/admin/content/seo';

function showStatus(msg, ok) {
  const el = document.getElementById('status');
  el.textContent = msg;
  el.className = 'status ' + (ok ? 'ok' : 'err');
  clearTimeout(el._t);
  el._t = setTimeout(() => { el.className = 'status'; }, 4000);
}

async function api(method, path, body) {
  const headers = {};
  const token = localStorage.getItem('token');
  if (token) headers['Authorization'] = 'Bearer ' + token;
  if (body) headers['Content-Type'] = 'application/json';
  const res = await fetch(API + path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status));
  return data;
}

const SOURCE_LABEL = { file: 'файл-override', default: 'дефолт', generated: 'генерируется' };

function setBadge(name, source) {
  const el = document.getElementById('badge-' + (name === 'robots.txt' ? 'robots' : 'llms'));
  el.textContent = SOURCE_LABEL[source] || source;
  el.className = 'badge ' + source;
}

async function load() {
  try {
    const data = await api('GET', '/');
    for (const f of data.files) {
      const id = f.name === 'robots.txt' ? 'editor-robots' : 'editor-llms';
      document.getElementById(id).value = f.content;
      setBadge(f.name, f.source);
    }
  } catch (e) {
    showStatus('Загрузка не удалась: ' + e.message, false);
  }
}

const app = {
  async save(name) {
    try {
      const id = name === 'robots.txt' ? 'editor-robots' : 'editor-llms';
      const content = document.getElementById(id).value;
      await api('PUT', '/' + name, { content });
      setBadge(name, 'file');
      showStatus(name + ': файл сохранён. Публично виден с задержкой до 60 секунд.', true);
    } catch (e) {
      showStatus(name + ': ' + e.message, false);
    }
  },
  async reset(name) {
    if (!confirm('Удалить override ' + name + '? Файл вернётся к ' +
        (name === 'robots.txt' ? 'встроенному дефолту' : 'автогенерации из контента') + '.')) return;
    try {
      const res = await api('DELETE', '/' + name);
      await load();
      showStatus(name + ': сброс выполнен (источник: ' + (SOURCE_LABEL[res.source] || res.source) + ').', true);
    } catch (e) {
      showStatus(name + ': ' + e.message, false);
    }
  },
  logout() {
    localStorage.removeItem('token');
    location.href = '/login';
  },
};
window.app = app;

const nick = localStorage.getItem('nickname');
if (nick) document.getElementById('user-nickname').textContent = nick;
load();

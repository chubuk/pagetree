/* PageTree Theme editor — vanilla JS. XSS: user data → textContent only. */
(function () {
  'use strict';

  const API = '/api/admin/theme';
  let files = [];
  let current = null;
  let dirty = false;

  function showStatus(msg, ok) {
    const el = document.getElementById('status');
    el.textContent = msg;
    el.className = 'status ' + (ok ? 'ok' : 'err');
    setTimeout(() => { el.className = 'status'; }, ok ? 3000 : 8000);
  }

  async function api(method, path, body) {
    const opts = { method, headers: {} };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const token = localStorage.getItem('token');
    if (token) opts.headers['Authorization'] = 'Bearer ' + token;
    const resp = await fetch(API + path, opts);
    if (!resp.ok) {
      const err = await resp.json().catch(() => ({ error: resp.statusText }));
      throw new Error(err.error || resp.statusText);
    }
    return resp.json();
  }

  function setDirty(v) {
    dirty = v;
    document.getElementById('save-btn').disabled = !v || !current;
  }

  function renderFiles() {
    const box = document.getElementById('files');
    box.textContent = '';
    for (const f of files) {
      const div = document.createElement('div');
      div.className = 'file-item' + (f.editable ? '' : ' ro') + (f.path === current ? ' active' : '');
      div.textContent = f.path;
      div.title = f.path;
      if (f.editable) div.onclick = () => selectFile(f.path);
      box.appendChild(div);
    }
  }

  async function loadFiles() {
    const data = await api('GET', '/files');
    files = data.files || [];
    document.getElementById('theme-info').textContent =
      (data.on_disk ? 'Тема из content/theme' : 'Встроенная тема (при сохранении скопируется на диск)') +
      (data.version ? ' · v' + data.version : '');
    renderFiles();
  }

  async function selectFile(path) {
    if (dirty && !confirm('Несохранённые изменения будут потеряны. Продолжить?')) return;
    try {
      const data = await api('GET', '/file?path=' + encodeURIComponent(path));
      current = path;
      document.getElementById('editor').value = data.content;
      setDirty(false);
      renderFiles();
    } catch (e) {
      showStatus(e.message, false);
    }
  }

  async function save() {
    if (!current) return;
    const content = document.getElementById('editor').value;
    try {
      const data = await api('PUT', '/file', { path: current, content });
      setDirty(false);
      showStatus('Сохранено · v' + data.version, true);
      await loadFiles();
      refreshPreview();
    } catch (e) {
      showStatus('Не сохранено: ' + e.message, false);
    }
  }

  async function resetTheme() {
    if (!confirm('Заменить все файлы темы на встроенные по умолчанию?')) return;
    try {
      const data = await api('POST', '/reset');
      showStatus('Тема восстановлена · v' + data.version, true);
      current = null;
      document.getElementById('editor').value = '';
      setDirty(false);
      await loadFiles();
      refreshPreview();
    } catch (e) {
      showStatus(e.message, false);
    }
  }

  function refreshPreview() {
    const url = document.getElementById('preview-url').value.trim() || '/pages/';
    const sep = url.includes('?') ? '&' : '?';
    document.getElementById('preview').src = url + sep + '_ts=' + Date.now();
  }

  document.getElementById('editor').addEventListener('input', () => setDirty(true));
  window.addEventListener('beforeunload', (e) => {
    if (dirty) { e.preventDefault(); e.returnValue = ''; }
  });

  function logout() {
    ['token', 'nickname', 'role', 'user_id', 'impersonating', 'admin_token', 'admin_user_id', 'admin_nickname', 'admin_role']
      .forEach((k) => localStorage.removeItem(k));
    // Явный выход — на публичную главную (вход теперь там); истёкшая сессия
    // остаётся на /login, где показывается сообщение.
    window.location.href = '/';
  }

  window.app = { save, resetTheme, refreshPreview, logout };
  window.App = { logout };

  loadFiles().then(refreshPreview).catch((e) => showStatus(e.message, false));
})();

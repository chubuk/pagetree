/* Переключатель темы публичного сайта. Вынесен из layouts/layout-head.html:
   CSP (script-src 'self') блокирует инлайн-<script>. Держим в <head> ДО CSS —
   synchronous-загрузка сохраняет anti-FOUC поведение инлайна. */
(function () {
  'use strict';
  var KEY = 'theme', root = document.documentElement, L = { auto: 'Авто', light: 'Светлая', dark: 'Тёмная' };
  function stored() { try { return localStorage.getItem(KEY) || 'auto' } catch (e) { return 'auto' } }
  function sysDark() { return !!(window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches) }
  function apply(m) {
    var d = m === 'dark' || (m === 'auto' && sysDark());
    root.setAttribute('data-theme', d ? 'dark' : 'light');
    var b = document.querySelector('.theme-toggle');
    if (b) {
      b.textContent = L[m];
      b.title = 'Тема оформления: ' + L[m];
      b.setAttribute('aria-label', 'Тема оформления: ' + L[m] + '. Переключить');
    }
  }
  apply(stored());
  document.addEventListener('DOMContentLoaded', function () { apply(stored()) });
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('.theme-toggle');
    if (!b) return;
    var c = stored(), n = c === 'auto' ? 'light' : c === 'light' ? 'dark' : 'auto';
    try { localStorage.setItem(KEY, n) } catch (err) {}
    apply(n);
  });
  if (window.matchMedia) {
    try {
      matchMedia('(prefers-color-scheme: dark)').addEventListener('change', function () {
        if (stored() === 'auto') apply('auto');
      });
    } catch (e) {}
  }
})();

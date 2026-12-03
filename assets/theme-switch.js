/* Theme switch: auto (system) / light / dark, stored in localStorage("theme").
   Loaded from <head> without defer so the first paint already uses the right
   palette; the button label is filled in on DOMContentLoaded. */
(function () {
  var KEY = 'theme';
  var LABELS = { auto: 'Авто', light: 'Светлая', dark: 'Тёмная' };
  var root = document.documentElement;

  function stored() {
    try { return localStorage.getItem(KEY) || 'auto'; } catch (e) { return 'auto'; }
  }

  function systemDark() {
    return !!(window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches);
  }

  function apply(mode) {
    var dark = mode === 'dark' || (mode === 'auto' && systemDark());
    root.setAttribute('data-theme', dark ? 'dark' : 'light');
    document.querySelectorAll('.theme-toggle').forEach(function (btn) {
      btn.textContent = LABELS[mode];
      btn.title = 'Тема оформления: ' + LABELS[mode];
      btn.setAttribute('aria-label', 'Тема оформления: ' + LABELS[mode] + '. Переключить');
    });
  }

  apply(stored());
  document.addEventListener('DOMContentLoaded', function () { apply(stored()); });

  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('.theme-toggle');
    if (!btn) return;
    var cur = stored();
    var next = cur === 'auto' ? 'light' : cur === 'light' ? 'dark' : 'auto';
    try { localStorage.setItem(KEY, next); } catch (err) {}
    apply(next);
  });

  // while in auto mode, follow OS scheme changes without a reload
  if (window.matchMedia) {
    try {
      matchMedia('(prefers-color-scheme: dark)').addEventListener('change', function () {
        if (stored() === 'auto') apply('auto');
      });
    } catch (e) { /* older browsers: no live switching */ }
  }
})();

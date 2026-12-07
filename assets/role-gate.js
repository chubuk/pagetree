/* Role gate для админ-оболочек. Вынесен из HTML: CSP (script-src 'self')
   запрещает инлайн-скрипты. Поведение задаётся data-атрибутами тега:
   data-redirect="1"  — не admin/super_admin → редирект на /dashboard;
   data-nickname="1"  — подставить ник в #user-nickname. */
(function () {
  'use strict';
  var s = document.currentScript;
  var role = localStorage.getItem('role');
  if (!role) {
    try {
      var raw = (localStorage.getItem('token') || '').split('.')[1] || '';
      var b64 = raw.replace(/-/g, '+').replace(/_/g, '/');
      role = (JSON.parse(atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4))) || {}).role || '';
    } catch (e) { role = ''; }
  }
  var isAdmin = role === 'admin' || role === 'super_admin';
  if (isAdmin) {
    document.querySelectorAll('.header .admin-link').forEach(function (el) {
      el.style.display = '';
    });
  } else if (s && s.hasAttribute('data-redirect')) {
    window.location.replace('/dashboard');
  }
  if (s && s.hasAttribute('data-nickname')) {
    var el = document.getElementById('user-nickname');
    if (el) el.textContent = localStorage.getItem('nickname') || '';
  }
})();

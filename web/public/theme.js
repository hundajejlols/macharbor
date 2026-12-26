// Sets the theme before the first paint, so a dark panel does not flash white.
// A choice in Settings is kept in this browser; without one the device decides.
(() => {
  const dark = matchMedia('(prefers-color-scheme: dark)');
  let chosen = null;
  try {
    chosen = localStorage.getItem('mh_theme');
  } catch {
    // storage is blocked: the choice lasts until the page is loaded again
  }
  function apply() {
    document.documentElement.dataset.theme = chosen === 'light' || chosen === 'dark' ? chosen : dark.matches ? 'dark' : 'light';
  }
  apply();
  dark.addEventListener('change', apply);
  addEventListener('mh-theme', (e) => {
    chosen = e.detail;
    apply();
  });
  addEventListener('storage', (e) => {
    if (e.key !== 'mh_theme') return;
    chosen = e.newValue;
    apply();
  });
})();

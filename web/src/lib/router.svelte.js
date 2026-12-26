// Minimal History API router. Paths: /, /w/<id...>, /p/<project>,
// /new/{container,compose,machine,vm}, /settings/<section>. ?tab= names the tab of a page.
import { match } from './match.js';

let path = $state(typeof location === 'undefined' ? '/' : location.pathname);
const readTab = () => (typeof location === 'undefined' ? '' : new URLSearchParams(location.search).get('tab') || '');
let tab = $state(readTab());

export const router = {
  get path() {
    return path;
  },
  get tab() {
    return tab;
  },
  get route() {
    return match(path);
  },
};

export function navigate(to, { replace = false } = {}) {
  if (to !== location.pathname + location.search) {
    history[replace ? 'replaceState' : 'pushState'](null, '', to);
  }
  path = location.pathname;
  tab = readTab();
  window.scrollTo(0, 0);
}

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    path = location.pathname;
    tab = readTab();
  });
}

// link is an action for same-origin <a> elements: plain left clicks are
// routed client-side; modified clicks (new tab etc.) keep browser behaviour.
export function link(node) {
  const onclick = (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const href = node.getAttribute('href');
    if (!href || !href.startsWith('/') || node.target) return;
    e.preventDefault();
    navigate(href);
  };
  node.addEventListener('click', onclick);
  return { destroy: () => node.removeEventListener('click', onclick) };
}

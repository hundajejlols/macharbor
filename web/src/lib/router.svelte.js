// Minimal History API router. Paths: /, /w/<id...>, /p/<project>,
// /d/<device>, /new/{container,compose,machine,vm,device}, /settings/<section>.
// ?tab= names the tab of a page, ?on= the device for something new.
import { match } from './match.js';

let path = $state(typeof location === 'undefined' ? '/' : location.pathname);
const read = (name) => (typeof location === 'undefined' ? '' : new URLSearchParams(location.search).get(name) || '');
let tab = $state(read('tab'));
let on = $state(read('on'));

export const router = {
  get path() {
    return path;
  },
  get tab() {
    return tab;
  },
  get on() {
    return on;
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
  tab = read('tab');
  on = read('on');
  window.scrollTo(0, 0);
}

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    path = location.pathname;
    tab = read('tab');
    on = read('on');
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

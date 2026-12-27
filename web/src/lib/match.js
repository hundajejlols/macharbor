// Pure route matching for the History API router.

const STATIC = {
  '/': 'overview',
  '/new/container': 'create-container',
  '/new/compose': 'create-compose',
  '/new/machine': 'create-machine',
  '/new/vm': 'create-vm',
};

export function match(pathname) {
  const p = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (STATIC[p]) return { name: STATIC[p], params: {} };
  const settings = /^\/settings(?:\/([a-z]+))?$/.exec(p);
  if (settings) return { name: 'settings', params: { section: settings[1] || '' } };
  const library = /^\/library(?:\/([a-z0-9-]+))?$/.exec(p);
  if (library) return { name: 'library', params: { id: library[1] || '' } };
  if (p.startsWith('/w/') && p.length > 3) {
    try {
      const id = p.slice(3).split('/').map(decodeURIComponent).join('/');
      return { name: 'detail', params: { id } };
    } catch {
      // malformed escape
    }
  }
  if (/^\/p\/[^/]+$/.test(p)) {
    try {
      return { name: 'project', params: { id: decodeURIComponent(p.slice(3)) } };
    } catch {
      // malformed escape
    }
  }
  return { name: 'not-found', params: {} };
}

export function projectHref(name) {
  return '/p/' + encodeURIComponent(name);
}

export function detailHref(id) {
  return '/w/' + String(id).split('/').map(encodeURIComponent).join('/');
}

// Pure route matching for the History API router.

const STATIC = {
  '/': 'overview',
  '/new/container': 'create-container',
  '/new/compose': 'create-compose',
  '/new/machine': 'create-machine',
};

export function match(pathname) {
  const p = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (STATIC[p]) return { name: STATIC[p], params: {} };
  if (p.startsWith('/w/') && p.length > 3) {
    try {
      const id = p.slice(3).split('/').map(decodeURIComponent).join('/');
      return { name: 'detail', params: { id } };
    } catch {
      // malformed escape
    }
  }
  return { name: 'not-found', params: {} };
}

export function detailHref(id) {
  return '/w/' + String(id).split('/').map(encodeURIComponent).join('/');
}

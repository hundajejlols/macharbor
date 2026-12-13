// Closing behaviour shared by the admin menu and the object drawer:
// Escape or a pointer press outside the open element closes it.

// shouldDismiss tells whether an event should close an open element `node`.
// `ignore` lists further elements (e.g. the toggle button) that do not count
// as "outside".
export function shouldDismiss(event, node, ignore = []) {
  if (event.type === 'keydown') return event.key === 'Escape';
  if (event.type === 'pointerdown') {
    const t = event.target;
    return ![node, ...ignore].some((el) => el && el.contains(t));
  }
  return false;
}

// dismissable is a Svelte action: while mounted, it calls `onclose` when
// shouldDismiss says so. Options: { onclose, ignore: () => Element[] }.
export function dismissable(node, options) {
  let opts = options;
  const handler = (e) => {
    if (shouldDismiss(e, node, opts.ignore?.() ?? [])) opts.onclose(e);
  };
  document.addEventListener('keydown', handler);
  document.addEventListener('pointerdown', handler);
  return {
    update(next) {
      opts = next;
    },
    destroy() {
      document.removeEventListener('keydown', handler);
      document.removeEventListener('pointerdown', handler);
    },
  };
}

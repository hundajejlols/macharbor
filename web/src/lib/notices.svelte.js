// Transient notifications (toasts) shown in an aria-live region.

let seq = 0;
export const notices = $state([]);

export function notify(text, kind = 'info', ms = kind === 'error' ? 8000 : 4000) {
  const id = ++seq;
  notices.push({ id, text, kind });
  setTimeout(() => dismiss(id), ms);
}

export function dismiss(id) {
  const i = notices.findIndex((n) => n.id === id);
  if (i >= 0) notices.splice(i, 1);
}

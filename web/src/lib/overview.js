// NODE_TABS lists the sub-menu entries on the Node page.
export const NODE_TABS = [
  { value: 'overview', label: 'Overview' },
  { value: 'backups', label: 'Backups' },
  { value: 'server', label: 'Server' },
  { value: 'programs', label: 'Programs' },
  { value: 'shell', label: 'Shell' },
];

// overviewEmptyState picks what the overview shows instead of the list:
// null when there are workloads, 'engine-down' when every reported engine is
// unavailable (the list is unknown, not empty), otherwise 'empty'.
export function overviewEmptyState(engines, workloads) {
  if (workloads.length > 0) return null;
  if (engines.length > 0 && engines.every((e) => !e.available)) return 'engine-down';
  return 'empty';
}

// barPercent turns a percentage into a bar fill width: 0–100, and 0 for
// missing values (CPU can exceed 100% on several cores).
export function barPercent(p) {
  if (typeof p !== 'number' || !Number.isFinite(p) || p <= 0) return 0;
  return Math.min(p, 100);
}

export const ENGINE_NAME = { orbstack: 'OrbStack', tart: 'Tart', qemu: 'QEMU' };

export function engineName(engine) {
  return ENGINE_NAME[engine] || engine;
}

// pickNodeTab turns ?tab= into a tab of this page.
export function pickNodeTab(value) {
  return NODE_TABS.some((t) => t.value === value) ? value : NODE_TABS[0].value;
}

// engineDown explains why there is no list of apps.
export function engineDown(engines, hostname) {
  const e = engines.find((x) => !x.available);
  const title = e?.reason || `${engineName(e?.engine)} is unavailable`;
  if (title === 'OrbStack is not running') {
    return { title, text: `None of your apps works until it starts. Open OrbStack on ${hostname || 'this Mac'} and this list comes back by itself.` };
  }
  if (title === 'OrbStack is not installed') return { title, text: 'Install it here and your apps can start.', install: true };
  return { title, text: 'Your apps are shown here as soon as this is solved.' };
}

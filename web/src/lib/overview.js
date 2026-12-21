// NODE_TABS lists the sub-menu entries on the Node page.
export const NODE_TABS = [
  { value: 'summary', label: 'Summary' },
  { value: 'backups', label: 'Backups' },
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

export const ENGINE_NAME = { orbstack: 'OrbStack' };

export function engineName(engine) {
  return ENGINE_NAME[engine] || engine;
}

// engineStatus is the "Information" text for one engine.
export function engineStatus(e) {
  if (e.available) return 'running';
  return e.reason ? `unavailable — ${e.reason}` : 'unavailable';
}

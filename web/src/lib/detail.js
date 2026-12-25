// Pure helpers for the workload page.

const SUMMARY = { value: 'summary', label: 'Summary' };
export const DISPLAY = { value: 'display', label: 'Display' };
export const CONSOLE = { value: 'console', label: 'Console' };
const LOGS = { value: 'logs', label: 'Logs' };

// detailTabs lists the sub-menu entries; containers have Console and Logs,
// machines have Console, and VMs have Display, Console, and Logs.
export function detailTabs(w) {
  if (w?.kind === 'container') return [SUMMARY, CONSOLE, LOGS];
  if (w?.kind === 'machine') return [SUMMARY, CONSOLE];
  if (w?.kind === 'vm') return [SUMMARY, DISPLAY, CONSOLE, LOGS];
  return [SUMMARY];
}

// pickTab keeps tab if the workload offers it, else falls back to the summary.
export function pickTab(tab, w) {
  return detailTabs(w).some((t) => t.value === tab) ? tab : SUMMARY.value;
}

// hasStats reports that a workload's CPU and RAM figures were really
// measured: it is running and the server says so (machines and VMs never do).
export function hasStats(w) {
  return !!w && w.state === 'running' && w.hasStats === true;
}

// workloadSample is the live value for the hour chart, matching what the
// server's collector records: machines and VMs have no series at all, a
// stopped container is zero, a running one with stats is its cpu/mem,
// anything else (failed stats, other states) is unknown.
export function workloadSample(w) {
  if (!w || w.kind === 'machine' || w.kind === 'vm') return null;
  if (w.state === 'stopped') return { cpu: 0, mem: 0 };
  if (!hasStats(w)) return null;
  return { cpu: w.cpuPercent || 0, mem: w.memBytes || 0 };
}

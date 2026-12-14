// Pure helpers for the workload page.

import { KIND_LABEL } from './format.js';
import { workloadLabel } from './tree.js';

const SUMMARY = { value: 'summary', label: 'Summary' };
export const CONSOLE = { value: 'console', label: 'Console' };
const LOGS = { value: 'logs', label: 'Logs' };

// detailTabs lists the sub-menu entries; the console exists for containers
// and machines, logs only for containers.
export function detailTabs(w) {
  if (w?.kind === 'container') return [SUMMARY, CONSOLE, LOGS];
  if (w?.kind === 'machine') return [SUMMARY, CONSOLE];
  return [SUMMARY];
}

// pickTab keeps tab if the workload offers it, else falls back to the summary.
export function pickTab(tab, w) {
  return detailTabs(w).some((t) => t.value === tab) ? tab : SUMMARY.value;
}

// hasStats reports that a workload's CPU and RAM figures were really
// measured: it is running and the server says so (machines never do).
export function hasStats(w) {
  return !!w && w.state === 'running' && w.hasStats === true;
}

// workloadSample is the live value for the hour chart, matching what the
// server's collector records: machines have no series at all, a stopped
// workload is zero, a running one with stats is its cpu/mem, anything else
// (failed stats, other states) is unknown.
export function workloadSample(w) {
  if (!w || w.kind === 'machine') return null;
  if (w.state === 'stopped') return { cpu: 0, mem: 0 };
  if (!hasStats(w)) return null;
  return { cpu: w.cpuPercent || 0, mem: w.memBytes || 0 };
}

// kindTitle is the kind for the page header ("Container “web”").
export function kindTitle(kind) {
  const l = KIND_LABEL[kind];
  return l ? l[0].toUpperCase() + l.slice(1) : 'Object';
}

// workloadHeading formats the page heading ("Container 101 (nginx)" or 'Container “nginx”').
export function workloadHeading(w) {
  const kind = kindTitle(w?.kind);
  return w?.vmid > 0 ? `${kind} ${workloadLabel(w)}` : `${kind} “${w?.name ?? ''}”`;
}

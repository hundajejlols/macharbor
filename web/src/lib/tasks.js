// Logic of the task log at the bottom of the panel.
import { vmStageLabel } from './vms.js';

const KEEP = 500; // as on the server

// mergeTasks adds a `tasks` event to the list; the newest task is first.
export function mergeTasks(list, { reset, tasks }) {
  const byId = new Map((reset ? [] : list).map((t) => [t.id, t]));
  for (const t of tasks) byId.set(t.id, t);
  return [...byId.values()].sort((a, b) => b.id - a.id).slice(0, KEEP);
}

const KIND = { vm: 'VM', compose: 'project', program: '', app: '' };
const TITLE = {
  install: (o) => `Install ${o}`,
  start: (o) => `Start ${o}`,
  stop: (o) => `Stop ${o}`,
  restart: (o) => `Restart ${o}`,
  delete: (o) => `Delete ${o}`,
  create: (o) => `Create ${o}`,
  backup: (o) => `Back up ${o}`,
  copy: (o) => `Restore ${o} as a copy`,
  replace: (o) => `Restore ${o} in place`,
};

export function taskTitle({ action, kind, name }) {
  if (kind === 'server' && action === 'undo') return `Put back: ${name}`;
  if (kind === 'server') return `Server setting: ${name}`;
  if (kind === 'panel') return action === 'update' ? `Update MacHarbor to ${name}` : `Restart MacHarbor into ${name}`;
  const object = `${KIND[kind] ?? kind} ${name}`.trim();
  return TITLE[action]?.(object) ?? `${action} ${object}`;
}

// taskStatus is the text of the Status column and the tone of its colour.
export function taskStatus(t) {
  if (t.state === 'running') return { text: t.percent === undefined ? 'Running' : `Running, ${t.percent}%`, tone: 'running' };
  if (t.state === 'canceled') return { text: 'Canceled', tone: 'muted' };
  if (t.state === 'failed') {
    const reason = (t.error || '').replace(/^exit status \d+: /, '').replace(/\s+/g, ' ');
    return { text: reason ? `Error: ${reason}` : 'Error', tone: 'error' };
  }
  return t.notes?.length ? { text: 'OK, with notes', tone: 'warn' } : { text: 'OK', tone: 'ok' };
}

export function taskDuration(t, now) {
  if (!t.end && t.state !== 'running') return '—';
  const s = Math.floor(((t.end ? Date.parse(t.end) : now) - Date.parse(t.start)) / 1000);
  if (s < 1) return '< 1 s'; // also when the clocks of the Mac and the browser differ
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

function stepLabel(step) {
  const label = vmStageLabel(step);
  return label[0].toUpperCase() + label.slice(1);
}

const time = (d, seconds) => d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', ...(seconds ? { second: '2-digit' } : {}) });
const day = (d) => d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });

export function taskStart(t, now) {
  const d = new Date(t.start);
  return d.toDateString() === new Date(now).toDateString() ? time(d, true) : `${day(d)}, ${time(d)}`;
}

export const taskUser = (t) => t.user || 'auto';

// taskFacts are the label and value pairs of an open row.
export function taskFacts(t, now) {
  const full = (s) => `${day(new Date(s))}, ${new Date(s).getFullYear()}, ${time(new Date(s), true)}`;
  return [
    ['Start', full(t.start)],
    ...(t.end ? [['End', full(t.end)]] : []),
    ['Duration', taskDuration(t, now)],
    ['User', taskUser(t)],
    ...(t.step ? [['Step', stepLabel(t.step)]] : []),
  ];
}

// openAtFirst: stored is the user's choice in this browser, or null.
export function openAtFirst(stored, narrow) {
  return stored ? stored === 'open' : !narrow;
}

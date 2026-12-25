// Start/stop/restart with a per-workload pending state shared by all views.
import { api } from './api.js';
import { notify } from './notices.svelte.js';
import { refresh } from './live.svelte.js';

export const pending = $state({}); // id of a workload or an app -> action in progress

export const ACTIONS = {
  start: { label: 'Start', done: 'Started', fail: 'Could not start' },
  stop: { label: 'Stop', done: 'Stopped', fail: 'Could not stop' },
  restart: { label: 'Restart', done: 'Restarted', fail: 'Could not restart' },
};

export function runAppAction(app, action) {
  if (app.kind !== 'compose') return runAction(app.items[0], action);
  return runAction(app, action, () => api.projectAction(app.name, action));
}

export async function runAction(w, action, call = () => api.action(w.id, action)) {
  if (pending[w.id]) return;
  pending[w.id] = action;
  try {
    await call();
    notify(`${ACTIONS[action].done}: ${w.name}`, 'success');
    await refresh();
  } catch (e) {
    if (e.status !== 401) notify(`${ACTIONS[action].fail} “${w.name}”: ${e.message}`, 'error');
  } finally {
    delete pending[w.id];
  }
}

// canRun says whether an action makes sense in the current state.
export function canRun(w, action) {
  if (action === 'start') return w.state !== 'running' && w.state !== 'starting';
  if (action === 'stop') return w.state === 'running' || w.state === 'starting' || w.state === 'paused';
  return w.state === 'running';
}

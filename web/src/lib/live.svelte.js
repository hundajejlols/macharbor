// Live host and workload data from GET /api/events (SSE).
//
// EventSource cannot report HTTP status codes, so on a connection error we
// ask /api/me: a 401 there emits "unauthorized" (App shows Login); anything
// else means the server is unreachable or restarting, and we reconnect while
// showing a "Reconnecting…" indicator.
import { api, request } from './api.js';
import { mergeTasks } from './tasks.js';

const RETRY_MS = 3000;

export const live = $state({
  host: null,
  engines: [],
  workloads: [],
  tasks: [], // task log, newest first
  loaded: false, // first workloads payload received
  error: '', // last server-side sampling error
  reconnecting: false,
});

let es = null;
let retryTimer = 0;
let stopped = true;

function applyPayload(p) {
  live.engines = p.engines || [];
  live.workloads = p.workloads || [];
  live.loaded = true;
  live.error = '';
}

function open() {
  es = new EventSource('/api/events');
  es.addEventListener('open', () => {
    live.reconnecting = false;
  });
  es.addEventListener('host', (e) => {
    live.host = JSON.parse(e.data);
  });
  es.addEventListener('workloads', (e) => applyPayload(JSON.parse(e.data)));
  es.addEventListener('tasks', (e) => {
    live.tasks = mergeTasks(live.tasks, JSON.parse(e.data));
  });
  // The server's own `event: error` (a MessageEvent with data) shares its
  // name with the connection error event (a plain Event without data).
  es.addEventListener('error', (e) => {
    if (typeof e.data === 'string') {
      try {
        live.error = JSON.parse(e.data).error || 'Could not read the data';
      } catch {
        live.error = 'Could not read the data';
      }
      return;
    }
    onConnectionError();
  });
}

async function onConnectionError() {
  if (stopped) return;
  live.reconnecting = true;
  try {
    await api.me();
  } catch (err) {
    if (err.status === 401) {
      stop(); // App receives "unauthorized" from request()
      return;
    }
  }
  // A closed EventSource (non-200 answer) never retries by itself.
  if (!stopped && es && es.readyState === EventSource.CLOSED) {
    es.close();
    clearTimeout(retryTimer);
    retryTimer = setTimeout(() => !stopped && open(), RETRY_MS);
  }
}

export function start() {
  if (!stopped) return;
  stopped = false;
  open();
}

export function stop() {
  stopped = true;
  clearTimeout(retryTimer);
  if (es) es.close();
  es = null;
  live.reconnecting = false;
}

export function reset() {
  stop();
  live.host = null;
  live.engines = [];
  live.workloads = [];
  live.tasks = [];
  live.loaded = false;
  live.error = '';
}

// refresh fetches the list right away (after an action) instead of
// waiting for the next SSE tick.
export async function refresh() {
  try {
    applyPayload(await request('GET', '/api/workloads'));
  } catch {
    // SSE will catch up; request() already handles 401
  }
}

export function findWorkload(id) {
  return live.workloads.find((w) => w.id === id);
}

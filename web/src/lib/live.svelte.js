// Live host and workload data from GET /api/events (SSE).
//
// EventSource cannot report HTTP status codes, so on a connection error we
// ask /api/me: a 401 there emits "unauthorized" (App shows Login); anything
// else means the server is unreachable or restarting, and we reconnect while
// showing a "Reconnecting…" indicator.
import { api, request } from './api.js';
import { deviceHost, deviceView } from './devices.js';
import { mergeTasks } from './tasks.js';

const RETRY_MS = 3000;

export const live = $state({
  host: null,
  engines: [],
  workloads: [],
  devices: [], // paired Linux devices, see deviceView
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
  es.addEventListener('devices', (e) => {
    live.devices = JSON.parse(e.data).map(deviceView);
  });
  es.addEventListener('device-hosts', (e) => {
    const hosts = JSON.parse(e.data);
    for (const d of live.devices) d.host = hosts[d.id] ?? null;
  });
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
  live.devices = [];
  live.tasks = [];
  live.loaded = false;
  live.error = '';
}

// refresh fetches the list right away (after an action) instead of
// waiting for the next SSE tick. device is the ID of a device, or '' for the Mac.
export async function refresh(device = '') {
  try {
    if (device) {
      const fresh = deviceView(await api.deviceList(device));
      live.devices = live.devices.map((d) => (d.id === device ? fresh : d));
      return;
    }
    applyPayload(await request('GET', '/api/workloads'));
  } catch {
    // SSE will catch up; request() already handles 401
  }
}

export const allWorkloads = () => [...live.workloads, ...live.devices.flatMap((d) => d.workloads)];

// deviceOf returns the device of a workload or an app, undefined for the Mac.
export const deviceOf = (x) => (x?.device ? live.devices.find((d) => d.id === x.device) : undefined);

export const macName = () => live.host?.hostname || 'this Mac';

// placeName is where a workload or an app runs; '' while there is only the Mac.
export const placeName = (x) => (live.devices.length ? (deviceOf(x)?.name ?? macName()) : '');

// hostFor is the name in the web address of an app.
export const hostFor = (x) => {
  const d = deviceOf(x);
  return d ? deviceHost(d.address) : typeof location === 'undefined' ? '' : location.hostname;
};

// Thin fetch wrapper for the MacHarbor API.
//
// - Mutations carry the X-CSRF-Token header (token from /api/me or login).
// - A 401 (except from the login form itself) emits "unauthorized" on
//   `events`, which the App uses to switch to the login screen.
// - Failures throw ApiError whose message is the API's `error` text.

import { splitRef } from './devices.js';

export const events = new EventTarget();

let csrf = '';

export function setCsrf(token) {
  csrf = token || '';
}

export class ApiError extends Error {
  constructor(message, status, field = '') {
    super(message);
    this.name = 'ApiError';
    this.error = message;
    this.status = status;
    this.field = field; // the part of a form that the message is about
  }
}

const SAFE = new Set(['GET', 'HEAD']);

export async function request(method, path, body, { signal, headers: extra } = {}) {
  const headers = { Accept: 'application/json, text/plain', ...extra };
  const init = { method, headers, credentials: 'same-origin', cache: 'no-store', signal };
  if (!SAFE.has(method)) headers['X-CSRF-Token'] = csrf;
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }

  let res;
  try {
    res = await fetch(path, init);
  } catch (e) {
    if (e?.name === 'AbortError') throw e;
    throw new ApiError('Cannot reach the server', 0);
  }

  if (res.status === 401 && path !== '/api/login') {
    events.dispatchEvent(new Event('unauthorized'));
  }
  if (!res.ok) {
    let msg = '';
    let field = '';
    try {
      ({ error: msg = '', field = '' } = await res.json());
    } catch {
      // not JSON
    }
    throw new ApiError(msg || `Server error (${res.status})`, res.status, field);
  }
  if (res.status === 204) return null;
  const type = res.headers.get('Content-Type') || '';
  return type.includes('application/json') ? res.json() : res.text();
}

// workloadPath builds /api/workloads/<id>[/<action>] keeping the ID's
// slashes as path separators (the server routes on {id...}).
export function workloadPath(id, action) {
  const { device, rest } = splitRef(id);
  const segs = rest.split('/').map(segment).join('/');
  return `${base(device)}/workloads/${segs}` + (action ? `/${action}` : '');
}

// segment refuses what the browser would resolve to another address.
function segment(s) {
  if (s === '.' || s === '..') throw new Error('Object not found');
  return encodeURIComponent(s);
}

// base is where the calls for the Mac ('') or a device begin.
const base = (device) => (device ? `/api/devices/${encodeURIComponent(device)}` : '/api');

function projectPath(ref) {
  const { device, rest } = splitRef(ref);
  return `${base(device)}/projects/${segment(rest)}`;
}

// headerValue drops what fetch refuses in a header, e.g. from a mistyped code.
const headerValue = (s) => String(s).replace(/[^\x20-\x7e]/g, '?');

export const api = {
  async login(username, password) {
    const out = await request('POST', '/api/login', { username, password });
    setCsrf(out.csrf);
    return out;
  },
  async me() {
    const out = await request('GET', '/api/me');
    setCsrf(out.csrf);
    return out;
  },
  async logout() {
    try {
      await request('POST', '/api/logout');
    } finally {
      setCsrf('');
    }
  },
  // First-run setup: the account, with the code from the link in the terminal,
  // then the rest while logged in.
  setup: (code) => request('GET', '/api/setup', undefined, { headers: { 'X-Setup-Code': headerValue(code) } }),
  createAccount: (code, account) => request('POST', '/api/setup', account, { headers: { 'X-Setup-Code': headerValue(code) } }),
  firstRun: () => request('GET', '/api/first-run'),
  finishFirstRun: (choices) => request('POST', '/api/first-run', choices),
  server: () => request('GET', '/api/server'),
  applyServer: (items) => request('POST', '/api/server/apply', { items }),
  undoServer: (items) => request('POST', '/api/server/undo', { items }),
  restartServer: () => request('POST', '/api/server/restart'),
  // Works without a login; the token is the secret.
  restartTest: (token, signal) => request('GET', `/api/restart/${encodeURIComponent(token)}`, undefined, { signal }),
  skipServer: (id) => request('POST', `/api/server/${encodeURIComponent(id)}/skip`),
  programs: () => request('GET', '/api/programs'),
  installProgram: (id) => request('POST', `/api/programs/${encodeURIComponent(id)}/install`),
  cancelProgram: (id) => request('POST', `/api/programs/${encodeURIComponent(id)}/cancel`),
  library: () => request('GET', '/api/library'),
  librarySuggestion: (id) => request('GET', `/api/library/${encodeURIComponent(id)}`),
  libraryLogin: (id) => request('GET', `/api/library/${encodeURIComponent(id)}/login`),
  libraryFolders: (path) => request('GET', `/api/library-folders?path=${encodeURIComponent(path)}`),
  installApp: (id, values) => request('POST', `/api/library/${encodeURIComponent(id)}/install`, values),
  cancelApp: (id) => request('POST', `/api/library/${encodeURIComponent(id)}/cancel`),
  dismissApp: (id) => request('POST', `/api/library/${encodeURIComponent(id)}/dismiss`),
  workloads: () => request('GET', '/api/workloads'),
  action: (id, action) => request('POST', workloadPath(id, action)),
  projectAction: (name, action) => request('POST', `${projectPath(name)}/${action}`),
  project: (name) => request('GET', projectPath(name)),
  details: (id) => request('GET', workloadPath(id, 'details')),
  removeProject: (name) => request('DELETE', projectPath(name)),
  remove: (id) => request('DELETE', workloadPath(id)),
  consoleLogin: (id) => request('GET', workloadPath(id, 'console-login')),
  setConsoleLogin: (id, { user, password, panelPassword }) =>
    request('PUT', workloadPath(id, 'console-login'), { user, password, panelPassword }),
  removeConsoleLogin: (id, panelPassword) => request('DELETE', workloadPath(id, 'console-login'), { panelPassword }),
  logs: (id, tail = 200) => request('GET', workloadPath(id, 'logs') + `?tail=${tail}`),
  createContainer: (spec, console, device = '') => request('POST', `${base(device)}/containers`, { ...spec, console }),
  createCompose: (project, yaml, console, device = '') => request('POST', `${base(device)}/compose`, { project, yaml, console }),
  createMachine: (distro, name, console) => request('POST', '/api/machines', { distro, name, console }),
  distros: () => request('GET', '/api/machines/distros'),
  vmEngines: () => request('GET', '/api/vms/engines'),
  createVM: (spec) => request('POST', '/api/vms', spec),
  vmJob: () => request('GET', '/api/vms/jobs'),
  cancelVMJob: (id) => request('POST', `/api/vms/jobs/${encodeURIComponent(id)}/cancel`),
  isos: () => request('GET', '/api/vms/isos'),
  deleteISO: (name) => request('DELETE', `/api/vms/isos/${encodeURIComponent(name)}`),
  ejectISO: (id) => request('POST', workloadPath(id, 'eject-iso')),
  setAutoStart: (id, enabled) => request('PUT', workloadPath(id, 'autostart'), { enabled }),
  // Uploads a file; onprogress gets 0 to 1. fetch cannot report progress.
  uploadISO: (name, file, { onprogress, signal } = {}) =>
    new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', `/api/vms/isos?name=${encodeURIComponent(name)}`);
      xhr.setRequestHeader('X-CSRF-Token', csrf);
      xhr.setRequestHeader('Content-Type', 'application/octet-stream');
      xhr.upload.onprogress = (e) => e.lengthComputable && onprogress?.(e.loaded / e.total);
      xhr.onload = () => {
        if (xhr.status === 401) events.dispatchEvent(new Event('unauthorized'));
        let body = {};
        try {
          body = JSON.parse(xhr.responseText);
        } catch {
          // not JSON
        }
        if (xhr.status === 201) resolve(body);
        else reject(new ApiError(body.error || `Server error (${xhr.status})`, xhr.status));
      };
      xhr.onerror = () => reject(new ApiError('The upload was interrupted', 0));
      xhr.onabort = () => reject(new DOMException('Upload cancelled', 'AbortError'));
      signal?.addEventListener('abort', () => xhr.abort(), { once: true });
      xhr.send(file);
    }),
  displayTicket: (id) => request('POST', workloadPath(id, 'display-ticket')),
  displayURL: (id, ticket, loc = globalThis.location) =>
    `${loc.protocol === 'https:' ? 'wss:' : 'ws:'}//${loc.host}${workloadPath(id, 'display')}?ticket=${encodeURIComponent(ticket)}`,
  // The settings of MacHarbor itself.
  settings: () => request('GET', '/api/settings'),
  saveSettings: (change) => request('PUT', '/api/settings', change),
  changeAccount: (change) => request('POST', '/api/settings/account', change),
  logoutOthers: () => request('POST', '/api/settings/logout-others'),
  removeSavedLogin: (key, panelPassword) => request('DELETE', '/api/settings/console-logins', { key, panelPassword }),
  movePanel: (port) => request('POST', '/api/settings/port', { port }),
  newCertificate: () => request('POST', '/api/settings/certificate'),
  checkUpdate: () => request('POST', '/api/settings/check-update'),
  rollback: (version) => request('POST', '/api/settings/rollback', { version }),
  setupAgain: () => request('POST', '/api/settings/setup'),
  removePanel: () => request('POST', '/api/settings/remove'),
  update: ({ signal } = {}) => request('GET', '/api/update', undefined, { signal }),
  // Installs release tag, the one that update() offers; the server keeps
  // running the old version until restartUpdate().
  startUpdate: (tag) => request('POST', '/api/update', { tag }),
  restartUpdate: () => request('POST', '/api/update/restart'),
  // The backup folder, its backups and the running or last job.
  backups: () => request('GET', '/api/backups'),
  // What a backup of workload id would contain.
  backupPlan: (id) => request('GET', `/api/backups/plan?id=${encodeURIComponent(id)}`),
  startBackup: (id, include) => request('POST', '/api/backups', { id, include }),
  restoreBackup: (backup, mode) => request('POST', `/api/backups/${encodeURIComponent(backup)}/restore`, { mode }),
  deleteBackup: (backup) => request('DELETE', `/api/backups/${encodeURIComponent(backup)}`),
  cancelBackup: () => request('POST', '/api/backups/cancel'),
  setBackupFolder: (folder) => request('PUT', '/api/backups/settings', { folder }),
  // The daily run: {enabled, time, keep}.
  setAutoBackup: (auto) => request('PUT', '/api/backups/settings', { auto }),
  // History of a target ("host", "@<device>/host" or a workload ID) over
  // hour|day|week|month|year.
  metrics: (target, range, { signal } = {}) => {
    const { device, rest } = splitRef(target);
    return request('GET', `${base(device)}/metrics?target=${encodeURIComponent(rest)}&range=${encodeURIComponent(range)}`, undefined, { signal });
  },
  // Linux devices.
  addDevice: (address, code) => request('POST', '/api/devices', { address, code }),
  changeDevice: (id, name, address) => request('PUT', base(id), { name, address }),
  removeDevice: (id) => request('DELETE', base(id)),
  retryDevice: (id) => request('POST', `${base(id)}/retry`),
  deviceList: (id) => request('GET', `${base(id)}/workloads`),
};

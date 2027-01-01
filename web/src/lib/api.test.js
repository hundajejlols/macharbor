import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, events, request, setCsrf, workloadPath } from './api.js';

function jsonResponse(status, body) {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
  });
}

describe('request', () => {
  let fetchMock;
  beforeEach(() => {
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    setCsrf('tok-123');
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    setCsrf('');
  });

  it('sends X-CSRF-Token and a JSON body on mutations', async () => {
    fetchMock.mockResolvedValue(jsonResponse(201, { id: 'orbstack/container/abc' }));
    const out = await request('POST', '/api/containers', { name: 'web' });
    expect(out).toEqual({ id: 'orbstack/container/abc' });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/containers');
    expect(init.method).toBe('POST');
    expect(init.headers['X-CSRF-Token']).toBe('tok-123');
    expect(init.headers['Content-Type']).toBe('application/json');
    expect(JSON.parse(init.body)).toEqual({ name: 'web' });
  });

  it('startUpdate sends the tag with the CSRF token', async () => {
    fetchMock.mockResolvedValue(jsonResponse(202, { state: 'downloading' }));
    expect(await api.startUpdate('v0.2.1')).toEqual({ state: 'downloading' });
    const [url, init] = fetchMock.mock.calls[0];
    expect([init.method, url]).toEqual(['POST', '/api/update']);
    expect(init.headers['X-CSRF-Token']).toBe('tok-123');
    expect(JSON.parse(init.body)).toEqual({ tag: 'v0.2.1' });
  });

  it('restartUpdate sends the CSRF token', async () => {
    fetchMock.mockResolvedValue(jsonResponse(202, { state: 'restarting' }));
    expect(await api.restartUpdate()).toEqual({ state: 'restarting' });
    const [url, init] = fetchMock.mock.calls[0];
    expect([init.method, url]).toEqual(['POST', '/api/update/restart']);
    expect(init.headers['X-CSRF-Token']).toBe('tok-123');
  });

  it('update passes its signal on, and a timeout means the server cannot be reached', async () => {
    fetchMock.mockImplementation(
      (_, { signal }) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason))),
    );
    const signal = AbortSignal.timeout(5);
    const answer = api.update({ signal });
    expect(fetchMock.mock.calls[0][1].signal).toBe(signal);
    await expect(answer).rejects.toMatchObject({ status: 0, message: 'Cannot reach the server' });
  });

  it('does not send the CSRF token on GET', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, { ok: true }));
    await request('GET', '/api/host');
    expect(fetchMock.mock.calls[0][1].headers['X-CSRF-Token']).toBeUndefined();
  });

  it('emits "unauthorized" on 401', async () => {
    fetchMock.mockResolvedValue(jsonResponse(401, { error: 'Login required' }));
    const seen = vi.fn();
    events.addEventListener('unauthorized', seen);
    try {
      await expect(request('GET', '/api/workloads')).rejects.toThrow('Login required');
    } finally {
      events.removeEventListener('unauthorized', seen);
    }
    expect(seen).toHaveBeenCalledTimes(1);
  });

  it('does not emit "unauthorized" for a failed login', async () => {
    fetchMock.mockResolvedValue(jsonResponse(401, { error: 'Invalid username or password' }));
    const seen = vi.fn();
    events.addEventListener('unauthorized', seen);
    try {
      await expect(request('POST', '/api/login', {})).rejects.toThrow('Invalid username or password');
    } finally {
      events.removeEventListener('unauthorized', seen);
    }
    expect(seen).not.toHaveBeenCalled();
  });

  it('throws the API error message with status and error field', async () => {
    fetchMock.mockResolvedValue(jsonResponse(502, { error: 'boom' }));
    const err = await request('POST', '/api/workloads/x/y/z/start').catch((e) => e);
    expect(err).toBeInstanceOf(Error);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.message).toBe('boom');
    expect(err.error).toBe('boom');
    expect(err.status).toBe(502);
  });

  it('falls back to a generic message for non-JSON errors', async () => {
    fetchMock.mockResolvedValue(new Response('gateway down', { status: 503 }));
    const err = await request('GET', '/api/host').catch((e) => e);
    expect(err.message).toBe('Server error (503)');
  });

  it('reports a network failure', async () => {
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'));
    const err = await request('GET', '/api/host').catch((e) => e);
    expect(err.message).toBe('Cannot reach the server');
    expect(err.status).toBe(0);
  });

  it('returns null on 204 and text for text/plain', async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    expect(await request('DELETE', '/api/workloads/a/b/c')).toBeNull();
    fetchMock.mockResolvedValueOnce(new Response('line1\nline2', { status: 200, headers: { 'Content-Type': 'text/plain; charset=utf-8' } }));
    expect(await request('GET', '/api/workloads/a/b/c/logs?tail=200')).toBe('line1\nline2');
  });
});

describe('workloadPath', () => {
  it('refuses an id that leads somewhere else', () => {
    expect(() => workloadPath('@ab12/docker/container/../../../x', 'stop')).toThrow('Object not found');
  });
  it('keeps the slashes of an ID in the URL path', () => {
    expect(workloadPath('orbstack/container/3f9a', 'start')).toBe('/api/workloads/orbstack/container/3f9a/start');
    expect(workloadPath('orbstack/machine/ubuntu-test')).toBe('/api/workloads/orbstack/machine/ubuntu-test');
  });
  it('escapes unsafe characters within a segment', () => {
    expect(workloadPath('a/b/c d?', 'logs')).toBe('/api/workloads/a/b/c%20d%3F/logs');
  });
});

describe('api.metrics', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('GETs /api/metrics with an escaped target and range, passing the signal', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { step: 10, points: [] }));
    vi.stubGlobal('fetch', fetchMock);
    const ctl = new AbortController();
    expect(await api.metrics('host', 'hour', { signal: ctl.signal })).toEqual({ step: 10, points: [] });
    await api.metrics('orbstack/container/a b', 'week');
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/metrics?target=host&range=hour');
    expect(init.method).toBe('GET');
    expect(init.signal).toBe(ctl.signal);
    expect(fetchMock.mock.calls[1][0]).toBe('/api/metrics?target=orbstack%2Fcontainer%2Fa%20b&range=week');
  });
});

describe('create calls send the console login', () => {
  let fetchMock;
  const login = { user: 'admin', password: 'longenough' };
  beforeEach(() => {
    fetchMock = vi.fn().mockResolvedValue(jsonResponse(201, { id: 'x' }));
    vi.stubGlobal('fetch', fetchMock);
  });
  afterEach(() => vi.unstubAllGlobals());
  const body = () => JSON.parse(fetchMock.mock.calls[0][1].body);

  it('createContainer', async () => {
    await api.createContainer({ name: 'web', image: 'nginx' }, login);
    expect(fetchMock.mock.calls[0][0]).toBe('/api/containers');
    expect(body()).toEqual({ name: 'web', image: 'nginx', console: login });
  });
  it('createCompose', async () => {
    await api.createCompose('media', 'services: {}', login);
    expect(body()).toEqual({ project: 'media', yaml: 'services: {}', console: login });
  });
  it('createMachine', async () => {
    await api.createMachine('ubuntu', 'dev', login);
    expect(body()).toEqual({ distro: 'ubuntu', name: 'dev', console: login });
  });
});

describe('console login calls', () => {
  let fetchMock;
  beforeEach(() => {
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    setCsrf('tok');
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    setCsrf('');
  });
  const id = 'orbstack/machine/m1';
  const url = '/api/workloads/orbstack/machine/m1/console-login';

  it('reads the login', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, { set: false }));
    expect(await api.consoleLogin(id)).toEqual({ set: false });
    expect(fetchMock.mock.calls[0][0]).toBe(url);
    expect(fetchMock.mock.calls[0][1].method).toBe('GET');
  });
  it('sets the login with PUT, a body and CSRF', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }));
    await api.setConsoleLogin(id, { user: 'bob', password: 'p', panelPassword: 'q', extra: 1 });
    const [u, init] = fetchMock.mock.calls[0];
    expect(u).toBe(url);
    expect(init.method).toBe('PUT');
    expect(init.headers['X-CSRF-Token']).toBe('tok');
    expect(JSON.parse(init.body)).toEqual({ user: 'bob', password: 'p', panelPassword: 'q' });
  });
  it('removes the login with DELETE and a body', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }));
    await api.removeConsoleLogin(id, 'q');
    const [u, init] = fetchMock.mock.calls[0];
    expect(u).toBe(url);
    expect(init.method).toBe('DELETE');
    expect(init.headers['X-CSRF-Token']).toBe('tok');
    expect(JSON.parse(init.body)).toEqual({ panelPassword: 'q' });
  });
});

describe('backup calls', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('use the backup routes', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, {}));
    vi.stubGlobal('fetch', fetchMock);
    await api.backups();
    await api.backupPlan('orbstack/container/abc');
    await api.startBackup('orbstack/container/abc', ['/a b']);
    await api.restoreBackup('20261221-100000-n8n', 'copy');
    await api.deleteBackup('20261221-100000-n8n');
    await api.cancelBackup();
    await api.setBackupFolder('/Volumes/Backup');
    await api.setAutoBackup({ enabled: true, time: '03:00', keep: 7 });
    expect(fetchMock.mock.calls.map(([url, init]) => [init.method, url, init.body && JSON.parse(init.body)])).toEqual([
      ['GET', '/api/backups', undefined],
      ['GET', '/api/backups/plan?id=orbstack%2Fcontainer%2Fabc', undefined],
      ['POST', '/api/backups', { id: 'orbstack/container/abc', include: ['/a b'] }],
      ['POST', '/api/backups/20261221-100000-n8n/restore', { mode: 'copy' }],
      ['DELETE', '/api/backups/20261221-100000-n8n', undefined],
      ['POST', '/api/backups/cancel', undefined],
      ['PUT', '/api/backups/settings', { folder: '/Volumes/Backup' }],
      ['PUT', '/api/backups/settings', { auto: { enabled: true, time: '03:00', keep: 7 } }],
    ]);
  });
});

describe('VM and display calls', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    setCsrf('');
  });

  it('uses the VM and display endpoints', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, {}));
    vi.stubGlobal('fetch', fetchMock);
    setCsrf('tok-vm');

    await api.vmEngines();
    await api.createVM({ engine: 'tart', name: 'mhbtest-vm', source: 'ghcr.io/cirruslabs/ubuntu:latest', cpu: 2, memoryMB: 4096, diskGB: 20 });
    await api.vmJob();
    await api.cancelVMJob('vmjob-1');
    await api.displayTicket('tart/vm/mhbtest-vm');

    expect(fetchMock.mock.calls.map(([url, init]) => [init.method, url, init.headers['X-CSRF-Token'], init.body && JSON.parse(init.body)])).toEqual([
      ['GET', '/api/vms/engines', undefined, undefined],
      ['POST', '/api/vms', 'tok-vm', { engine: 'tart', name: 'mhbtest-vm', source: 'ghcr.io/cirruslabs/ubuntu:latest', cpu: 2, memoryMB: 4096, diskGB: 20 }],
      ['GET', '/api/vms/jobs', undefined, undefined],
      ['POST', '/api/vms/jobs/vmjob-1/cancel', 'tok-vm', undefined],
      ['POST', '/api/workloads/tart/vm/mhbtest-vm/display-ticket', 'tok-vm', undefined],
    ]);
  });

  it('builds WebSocket display URLs with encoded ticket', () => {
    expect(api.displayURL('tart/vm/mhbtest-vm', 'abc+123/=', { protocol: 'https:', host: 'mac.local:8443' })).toBe(
      'wss://mac.local:8443/api/workloads/tart/vm/mhbtest-vm/display?ticket=abc%2B123%2F%3D',
    );
    expect(api.displayURL('tart/vm/my vm', 'tok', { protocol: 'http:', host: 'localhost:8080' })).toBe(
      'ws://localhost:8080/api/workloads/tart/vm/my%20vm/display?ticket=tok',
    );
  });
});

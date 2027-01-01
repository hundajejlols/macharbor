import { describe, expect, it } from 'vitest';
import { appSample, buildApps } from './apps.js';
import { api, workloadPath } from './api.js';
import { deviceBanner, deviceHost, deviceTag, deviceView, routeDevice, splitRef, twin, when } from './devices.js';
import { checkContainer } from './forms.js';
import { detailHref, match, projectHref } from './match.js';
import { listRows } from './tree.js';

const box = (name, more = {}) => ({ id: `docker/container/${name}`, name, kind: 'container', engine: 'docker', state: 'running', hasStats: true, cpuPercent: 1, memBytes: 10, ports: [], composeProject: '', ...more });
const pi = (more = {}) => deviceView({ id: 'd1', name: 'pi', address: '192.0.2.24', link: 'online', engines: [{ engine: 'docker', available: true }], workloads: [box('uptime')], ...more });

describe('references', () => {
  it('tell the device and the object apart', () => {
    expect(splitRef('@d1/docker/container/a')).toEqual({ device: 'd1', rest: 'docker/container/a' });
    expect(splitRef('orbstack/container/a')).toEqual({ device: '', rest: 'orbstack/container/a' });
    expect(splitRef('@d1')).toEqual({ device: 'd1', rest: '' });
  });
  it('become addresses of pages and back', () => {
    const id = pi().workloads[0].id;
    expect(match(detailHref(id))).toEqual({ name: 'detail', params: { id } });
    expect(match(projectHref('@d1/media'))).toEqual({ name: 'project', params: { id: '@d1/media' } });
    expect(match('/d/d1')).toEqual({ name: 'device', params: { id: 'd1' } });
    expect(match('/new/device').name).toBe('add-device');
    for (const p of ['/d/', '/d/a/b', '/p/a/b', '/p/@d1/a/b']) expect(match(p).name).toBe('not-found');
  });
  it('name the device of a page', () => {
    expect(routeDevice(match('/d/d1'))).toBe('d1');
    expect(routeDevice(match('/w/@d1/docker/container/a'))).toBe('d1');
    expect(routeDevice(match('/p/@d1/media'))).toBe('d1');
    expect(routeDevice(match('/w/orbstack/container/a'))).toBe('');
    expect(routeDevice(match('/'))).toBe('');
  });
});

describe('calls', () => {
  const calls = [];
  const call = async (fn) => {
    calls.length = 0;
    globalThis.fetch = async (path, init) => {
      calls.push(`${init.method} ${path}`);
      return new Response(null, { status: 204 });
    };
    await fn();
    return calls[0];
  };
  it('go to the device of the object', async () => {
    expect(workloadPath('@d1/docker/container/a', 'logs')).toBe('/api/devices/d1/workloads/docker/container/a/logs');
    expect(workloadPath('orbstack/container/a', 'logs')).toBe('/api/workloads/orbstack/container/a/logs');
    expect(await call(() => api.remove('@d1/docker/container/a'))).toBe('DELETE /api/devices/d1/workloads/docker/container/a');
    expect(await call(() => api.projectAction('@d1/media', 'stop'))).toBe('POST /api/devices/d1/projects/media/stop');
    expect(await call(() => api.projectAction('media', 'stop'))).toBe('POST /api/projects/media/stop');
    expect(await call(() => api.removeProject('@d1/media'))).toBe('DELETE /api/devices/d1/projects/media');
    expect(await call(() => api.metrics('@d1/host', 'hour'))).toBe('GET /api/devices/d1/metrics?target=host&range=hour');
    expect(await call(() => api.metrics('@d1/docker/container/a', 'hour'))).toBe('GET /api/devices/d1/metrics?target=docker%2Fcontainer%2Fa&range=hour');
    expect(await call(() => api.metrics('host', 'hour'))).toBe('GET /api/metrics?target=host&range=hour');
    expect(await call(() => api.createContainer({}, undefined, 'd1'))).toBe('POST /api/devices/d1/containers');
    expect(await call(() => api.createCompose('a', 'b', undefined, ''))).toBe('POST /api/compose');
  });
});

describe('apps on two sides', () => {
  const mac = [{ ...box('uptime'), id: 'orbstack/container/u', engine: 'orbstack' }, { ...box('db', { composeProject: 'media' }), id: 'orbstack/container/db' }];
  const device = pi({ workloads: [box('uptime'), box('db', { composeProject: 'media' })] });
  it('with the same name stay apart', () => {
    const apps = buildApps([...mac, ...device.workloads]);
    expect(apps.map((a) => [a.id, a.ref, a.device, a.href])).toEqual([
      ['project/media', 'media', '', '/p/media'],
      ['project/@d1/media', '@d1/media', 'd1', '/p/@d1/media'],
      ['orbstack/container/u', undefined, '', '/w/orbstack/container/u'],
      ['@d1/docker/container/uptime', undefined, 'd1', '/w/%40d1/docker/container/uptime'],
    ].map((x) => [x[0], x[1], x[2], x[3].replace('%40', '@')]));
  });
  it('are marked in the left list only where they are open', () => {
    const route = match('/p/@d1/media');
    expect(listRows(mac, route).some((r) => r.current)).toBe(false);
    expect(listRows(device.workloads, route).filter((r) => r.current).map((r) => r.href)).toEqual(['/p/@d1/media']);
  });
  it('are named before one is deleted', () => {
    const all = [...mac, ...device.workloads];
    expect(twin(device.workloads[0], all, [device], 'Mac')).toBe('Mac');
    expect(twin(mac[0], all, [device], 'Mac')).toBe('pi');
    expect(twin({ name: 'media', device: 'd1' }, all, [device], 'Mac')).toBe('Mac');
    expect(twin({ name: 'other', device: 'd1' }, all, [device], 'Mac')).toBe('');
  });
});

describe('memory that is not measured', () => {
  it('is unknown and not zero', () => {
    const d = pi({ info: { protocol: 1, memoryMeasured: false, docker: { available: true } } });
    const [app] = buildApps(d.workloads);
    expect(app.cpu).toBe(1);
    expect(app.mem).toBe(null);
    expect(appSample(app)).toEqual({ cpu: 1, mem: 0 });
  });
  it('is not claimed while Docker is off', () => {
    expect(pi({ info: { protocol: 1, memoryMeasured: false, docker: { available: false } } }).measured).toBe(true);
  });
});

describe('a device', () => {
  it('says what is wrong', () => {
    expect(deviceBanner(pi())).toBe(null);
    expect(deviceTag(pi())).toBe('');
    expect(deviceTag(pi({ link: 'offline' }))).toBe('Offline');
    expect(deviceBanner(pi({ link: 'offline' })).action).toBe('retry');
    expect(deviceBanner(pi({ link: 'offline', blocked: true })).text).toContain('Local Network');
    expect(deviceBanner(pi({ link: 'refused' })).action).toBe('pair');
    expect(deviceBanner(pi({ link: 'connecting' }))).toBe(null);
    const down = pi({ engines: [{ engine: 'docker', available: false, reason: 'Docker is not running' }] });
    expect(deviceTag(down)).toBe('No Docker');
    expect(deviceBanner(down).title).toBe('Docker is not running on pi.');
    expect(deviceBanner(pi({ info: { protocol: 0 } })).title).toContain('older');
    expect(deviceBanner(pi({ info: { protocol: 2 } })).title).toContain('newer');
  });
  it('has an address for the browser', () => {
    expect(deviceHost('192.0.2.24')).toBe('192.0.2.24');
    expect(deviceHost('192.0.2.24:9000')).toBe('192.0.2.24');
    expect(deviceHost('pi.local')).toBe('pi.local');
    expect(deviceHost('2001:db8::1')).toBe('[2001:db8::1]');
    expect(deviceHost('[2001:db8::1]:9000')).toBe('[2001:db8::1]');
  });
  it('tells since when', () => {
    const now = new Date(2027, 0, 2, 9, 0);
    expect(when(new Date(2027, 0, 2, 8, 5), now)).toBe('08:05');
    expect(when(new Date(2027, 0, 1, 14, 32), now)).toBe('Jan 1, 14:32');
  });
});

describe('a new container on a device', () => {
  const form = (mac) => ({ image: 'a', name: 'a', restart: 'no', ports: [], folders: [{ mac, app: '/data' }], vars: [], login: { user: '', password: '', repeat: '' } });
  it('has no home folder', () => {
    expect(checkContainer(form('~/recipes'), [], true).errors['folder-0-mac']).toContain('/srv/recipes');
    expect(checkContainer(form('/srv/recipes'), [], true).errors).toEqual({});
    expect(checkContainer(form('~/recipes'), []).errors).toEqual({});
  });
});

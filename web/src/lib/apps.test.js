import { describe, expect, it } from 'vitest';
import { appCanRun, appPorts, appSample, buildApps, filterApps, mainAction, mainPort, partsLine, stateLabel } from './apps.js';

const c = (name, more = {}) => ({ id: `orbstack/container/${name}`, name, kind: 'container', state: 'running', ports: [], composeProject: '', image: 'i', ...more });
const photos = [
  c('photo-db', { vmid: 104, composeProject: 'photos', hasStats: true, cpuPercent: 1, memBytes: 10 }),
  c('photo-box', { vmid: 102, composeProject: 'photos', hasStats: true, cpuPercent: 30.5, memBytes: 100, ports: ['0.0.0.0:2283->80/tcp', '[::]:2283->80/tcp'] }),
];
const box = { id: 'orbstack/machine/box', name: 'box', kind: 'machine', state: 'running', vmid: 101, ports: [] };

describe('buildApps', () => {
  it('makes one entry per project, container and machine, in the order of the IDs', () => {
    const apps = buildApps([...photos, box, c('notes', { vmid: 100 }), c('new')]);
    expect(apps.map((a) => [a.kind, a.name, a.href])).toEqual([
      ['container', 'notes', '/w/orbstack/container/notes'],
      ['machine', 'box', '/w/orbstack/machine/box'],
      ['compose', 'photos', '/p/photos'],
      ['container', 'new', '/w/orbstack/container/new'],
    ]);
    expect(apps[2].items.map((w) => w.name)).toEqual(['photo-box', 'photo-db']);
  });
  it('keeps a container apart from a project of the same name', () => {
    const apps = buildApps([c('jellyfin'), c('server', { composeProject: 'jellyfin' })]);
    expect(new Set(apps.map((a) => a.id)).size).toBe(2);
  });
  it('adds up the readings of a project', () => {
    const [app] = buildApps(photos);
    expect([app.cpu, app.mem]).toEqual([31.5, 110]);
  });
  it('does not show a sum with an unknown part, and ignores stopped parts', () => {
    expect(buildApps([photos[1], { ...photos[0], hasStats: false }])[0].cpu).toBe(null);
    expect(buildApps([photos[1], { ...photos[0], state: 'stopped', hasStats: false }])[0].cpu).toBe(30.5);
    expect(buildApps([c('off', { state: 'stopped' })])[0].mem).toBe(null);
  });
  it('is empty without workloads', () => {
    expect(buildApps(undefined)).toEqual([]);
  });
});

describe('stateLabel', () => {
  const label = (...states) => stateLabel(buildApps(states.map((state, i) => c('a' + i, { composeProject: 'p', state })))[0]);
  it('is empty for what runs: only exceptions are named', () => {
    expect(label('running', 'running')).toBe('');
  });
  it('names stopped apps and stopped parts', () => {
    expect(label('stopped')).toBe('Stopped');
    expect(label('stopped', 'stopped')).toBe('Stopped');
    expect(label('running', 'stopped', 'running')).toBe('1 of 3 stopped');
  });
  it('names the other states', () => {
    expect(label('starting', 'running')).toBe('Starting');
    expect(label('paused')).toBe('Paused');
    expect(label('unknown')).toBe('Unknown state');
  });
});

describe('mainPort', () => {
  const port = (ports, state = 'running') => mainPort(buildApps([c('a', { ports, state })])[0]);
  it('is the lowest published TCP port', () => {
    expect(port(['0.0.0.0:7359->7359/udp', '0.0.0.0:8920->8920/tcp', '0.0.0.0:8096->8096/tcp', '5432/tcp'])).toEqual({ port: 8096, live: true });
  });
  it('is known but not live for a stopped app', () => {
    expect(port(['25565->25565/tcp'], 'stopped')).toEqual({ port: 25565, live: false });
  });
  it('is null without a published TCP port', () => {
    expect(port(['5432/tcp', '0.0.0.0:53->53/udp'])).toBe(null);
  });
  it('prefers a running part of a project', () => {
    const items = [c('a', { composeProject: 'p', state: 'stopped', ports: ['80->80/tcp'] }), c('b', { composeProject: 'p', ports: ['0.0.0.0:90->90/tcp'] })];
    expect(mainPort(buildApps(items)[0])).toEqual({ port: 90, live: true });
  });
});

describe('mainAction', () => {
  const act = (...ws) => mainAction(buildApps(ws)[0]);
  it('opens an app, starts a stopped one, and gives the rest a console', () => {
    expect(act(c('a', { ports: ['0.0.0.0:80->80/tcp'] }))).toBe('open');
    expect(act(c('a', { ports: ['80->80/tcp'], state: 'stopped' }))).toBe('start');
    expect(act(box)).toBe('console');
    expect(act({ ...box, state: 'stopped' })).toBe('start');
    expect(act(c('worker'))).toBe('console');
  });
  it('starts a project whose web part is stopped, and offers its page when nothing can be opened', () => {
    const db = c('db', { composeProject: 'p' });
    expect(act(db, c('web', { composeProject: 'p', state: 'stopped', ports: ['80->80/tcp'] }))).toBe('start');
    expect(act(db, c('job', { composeProject: 'p' }))).toBe('details');
  });
  it('opens Display for a running VM with display, Console without display, and Start when stopped', () => {
    const vm = { id: 'tart/vm/mhbtest-vm', name: 'mhbtest-vm', kind: 'vm', engine: 'tart', state: 'running', ports: [], hasDisplay: true };
    expect(act(vm)).toBe('display');
    expect(act({ ...vm, hasDisplay: false })).toBe('console');
    expect(act({ ...vm, state: 'stopped', hasDisplay: false })).toBe('start');
  });
});

describe('appCanRun', () => {
  it('offers start and stop for a project that runs in part', () => {
    const app = buildApps([c('a', { composeProject: 'p' }), c('b', { composeProject: 'p', state: 'stopped' })])[0];
    expect(['start', 'stop', 'restart'].map((a) => appCanRun(app, a))).toEqual([true, true, true]);
  });
  it('follows the state of a single app', () => {
    const can = (state) => ['start', 'stop', 'restart'].map((a) => appCanRun(buildApps([c('a', { state })])[0], a));
    expect(can('running')).toEqual([false, true, true]);
    expect(can('stopped')).toEqual([true, false, false]);
  });
});

describe('filterApps', () => {
  const apps = buildApps([...photos, c('notes', { image: 'example/pad' })]);
  const names = (q) => filterApps(apps, q).map((a) => a.name);
  it('finds by name, part, image and port', () => {
    expect(names('PHOTO-DB')).toEqual(['photos']);
    expect(names('pad')).toEqual(['notes']);
    expect(names('2283')).toEqual(['photos']);
    expect(names(' ')).toHaveLength(2);
    expect(names('nothing')).toEqual([]);
  });
});

describe('partsLine', () => {
  const app = (kind, name, ...items) => ({ kind, name, items: items.map(([n, ...ports]) => ({ name: n, ports: ports.map((p) => `0.0.0.0:${p}->${p}/tcp`) })) });
  it('lists the containers of a project and the ports besides the main one', () => {
    expect(partsLine(app('compose', 'homeflix', ['homeflix', 8096, 8920], ['homeflix-db']), 8096)).toBe('homeflix, homeflix-db; also port 8920');
  });
  it('names a lone container only when it is called differently', () => {
    expect(partsLine(app('compose', 'dashboard', ['job-dashboard', 8787]), 8787)).toBe('job-dashboard');
    expect(partsLine(app('compose', 'notes', ['notes', 3000]), 3000)).toBe('');
  });
  it('covers machines and single containers', () => {
    expect(partsLine(app('machine', 'ubuntu', ['ubuntu']))).toBe('Linux machine');
    expect(partsLine(app('container', 'dns', ['dns', 53, 80, 443]), 53)).toBe('Also ports 80, 443');
  });
  it('describes VMs with OS, engine, and IP when present', () => {
    expect(partsLine({ kind: 'vm', name: 'macos-lab', items: [{ name: 'macos-lab', engine: 'tart', os: 'darwin', ip: '192.0.2.10', ports: [] }] })).toBe(
      'macOS VM (Tart) · 192.0.2.10',
    );
    expect(partsLine({ kind: 'vm', name: 'ubuntu-vm', items: [{ name: 'ubuntu-vm', engine: 'tart', os: 'linux', ports: [] }] })).toBe('Linux VM (Tart)');
    expect(partsLine({ kind: 'vm', name: 'custom-vm', items: [{ name: 'custom-vm', engine: 'tart', ports: [] }] })).toBe('Virtual machine (Tart)');
  });
});

describe('appPorts', () => {
  const part = (state, ...ports) => ({ state, ports: ports.map((p) => `0.0.0.0:${p}->${p}/tcp`) });
  it('lists every TCP port once, lowest first, and says which ones answer', () => {
    expect(appPorts({ items: [part('running', 8920, 8096), part('stopped', 5432)] })).toEqual([
      { port: 5432, live: false },
      { port: 8096, live: true },
      { port: 8920, live: true },
    ]);
  });
  it('is live when one of two containers with the port runs', () => {
    expect(appPorts({ items: [part('stopped', 80), part('running', 80)] })).toEqual([{ port: 80, live: true }]);
  });
  it('leaves out UDP ports', () => {
    expect(appPorts({ items: [{ state: 'running', ports: ['0.0.0.0:53->53/udp'] }] })).toEqual([]);
  });
});

describe('appSample', () => {
  const run = (cpuPercent, memBytes) => ({ kind: 'container', state: 'running', hasStats: true, cpuPercent, memBytes });
  it('adds up the containers; a stopped one uses nothing', () => {
    expect(appSample({ items: [run(1, 10), run(2, 20), { kind: 'container', state: 'stopped' }] })).toEqual({ cpu: 3, mem: 30 });
  });
  it('is unknown when one of them is unknown', () => {
    expect(appSample({ items: [run(1, 10), { ...run(0, 0), hasStats: false }] })).toBe(null);
    expect(appSample({ items: [{ kind: 'machine', state: 'running' }] })).toBe(null);
  });
});

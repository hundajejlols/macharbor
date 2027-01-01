// Apps: what the overview lists. A Compose project is one app, and so is each
// other container and machine.
import { inDevice } from './devices.js';
import { hasStats, workloadSample } from './detail.js';
import { parsePorts } from './format.js';
import { detailHref, projectHref } from './match.js';
import { engineName } from './overview.js';
import { compareWorkloads, matchesQuery } from './tree.js';
import { vmOSLabel } from './vms.js';

export function buildApps(workloads) {
  const byID = new Map();
  for (const w of [...(workloads || [])].sort(compareWorkloads)) {
    const project = w.kind === 'container' && w.composeProject;
    const ref = project ? inDevice(w.device, project) : undefined; // names the project in calls
    const id = project ? `project/${ref}` : w.id;
    if (!byID.has(id)) {
      byID.set(id, { id, kind: project ? 'compose' : w.kind, ref, device: w.device || '', name: project || w.name, href: project ? projectHref(ref) : detailHref(w.id), items: [] });
    }
    byID.get(id).items.push(w);
  }
  return [...byID.values()].map((app) => ({ ...app, ...readings(app.items) }));
}

// readings adds up the running parts; null when one of them is not known.
function readings(items) {
  const on = items.filter((w) => w.state !== 'stopped');
  if (on.length === 0 || !on.every(hasStats)) return { cpu: null, mem: null };
  const sum = (field) => on.reduce((n, w) => n + (w[field] || 0), 0);
  return { cpu: sum('cpuPercent'), mem: on.some((w) => w.memBytes === null) ? null : sum('memBytes') };
}

// appSample is the live value of an app for the hour chart, or null.
export function appSample({ items }) {
  const all = items.map(workloadSample);
  if (all.includes(null)) return null;
  return all.reduce((sum, s) => ({ cpu: sum.cpu + s.cpu, mem: sum.mem + s.mem }), { cpu: 0, mem: 0 });
}

// stateLabel names an exception; '' for an app that simply runs.
export function stateLabel({ items }) {
  const count = (state) => items.filter((w) => w.state === state).length;
  if (count('starting')) return 'Starting';
  const stopped = count('stopped');
  if (stopped === items.length) return 'Stopped';
  if (stopped) return `${stopped} of ${items.length} stopped`;
  if (count('paused')) return 'Paused';
  return count('running') === items.length ? '' : 'Unknown state';
}

// tcpPorts are the published TCP ports of workload w, lowest first.
export function tcpPorts(w) {
  const ports = parsePorts(w.ports).filter((p) => p.host && !p.udp);
  return [...new Set(ports.map((p) => p.host))].sort((a, b) => a - b);
}

// appPorts are all TCP ports of an app, lowest first; live tells whether a
// container with that port runs.
export function appPorts({ items }) {
  const live = new Map();
  for (const w of items) for (const port of tcpPorts(w)) live.set(port, live.get(port) || w.state === 'running');
  return [...live].map(([port, on]) => ({ port, live: on })).sort((a, b) => a.port - b.port);
}

// mainPort is the address of an app: its lowest published TCP port. live tells
// whether its container runs.
export function mainPort({ items }) {
  for (const live of [true, false]) {
    const ports = items.filter((w) => (w.state === 'running') === live).flatMap(tcpPorts);
    if (ports.length) return { port: Math.min(...ports), live };
  }
  return null;
}

// mainAction is the one named button of an app.
export function mainAction(app) {
  const port = mainPort(app);
  if (port?.live) return 'open';
  if (appCanRun(app, 'start')) return 'start';
  if (app.kind === 'vm' && app.items[0]?.hasDisplay) return 'display';
  return app.items.length === 1 ? 'console' : 'details';
}

export function appCanRun({ items }, action) {
  const any = (...states) => items.some((w) => states.includes(w.state));
  if (action === 'start') return items.some((w) => w.state !== 'running' && w.state !== 'starting');
  if (action === 'stop') return any('running', 'starting', 'paused');
  return any('running');
}

export function filterApps(apps, query) {
  const q = (query || '').trim();
  return apps.filter((a) => a.items.some((w) => matchesQuery(w, q) || (q && tcpPorts(w).some((p) => String(p).includes(q)))));
}

function vmPartsLine(w) {
  const os = vmOSLabel(w?.os);
  const eng = w?.engine ? engineName(w.engine) : '';
  let label = os ? `${os} VM` : 'Virtual machine';
  if (eng) label += ` (${eng})`;
  return w?.ip ? `${label} · ${w.ip}` : label;
}

// partsLine is the line under the name of an app: its containers, when the name
// does not tell them, and its TCP ports besides the main one.
export function partsLine({ kind, name, items }, port) {
  const others = [...new Set(items.flatMap(tcpPorts))].filter((p) => p !== port).sort((a, b) => a - b);
  const names = items.map((w) => w.name).join(', ');
  const what = kind === 'machine' ? 'Linux machine' : kind === 'vm' ? vmPartsLine(items[0]) : names === name ? '' : names;
  const also = others.length ? `${others.length === 1 ? 'port' : 'ports'} ${others.join(', ')}` : '';
  return what && also ? `${what}; also ${also}` : what || (also && `Also ${also}`);
}

// Logic of the app library (routes/Library.svelte).

export function matchesApp(a, query) {
  return `${a.name} ${a.what} ${a.category}`.toLowerCase().includes(query.trim().toLowerCase());
}

// shelves groups the apps that match by what they are for.
export function shelves(apps, query) {
  const out = [];
  for (const a of apps.filter((x) => matchesApp(x, query))) {
    const shelf = out.find((s) => s.name === a.category);
    if (shelf) shelf.apps.push(a);
    else out.push({ name: a.category, apps: [a] });
  }
  return out;
}

const percent = ({ done = 0, total = 0 }) => (total ? Math.min(100, Math.floor((done / total) * 100)) : 0);
const mb = (n) => Math.round((n || 0) / 1e6);

// appSize is the download of all parts.
export function appSize(a) {
  const n = a.parts.reduce((sum, p) => sum + p.size, 0);
  return n < 1e9 ? `${mb(n)} MB` : `${(n / 1e9).toFixed(1)} GB`;
}

const port = (c) => (c.port ? `port ${c.port}` : '');

// footer is the last line of a tile; ready: OrbStack runs.
export function footer(a, ready) {
  switch (a.job?.state) {
    case 'failed':
      return { left: 'Not installed', right: '', tone: 'bad' };
    case 'removing':
      return { left: 'Removing', right: '' };
    case 'downloading':
      return { left: `Installing ${percent(a.job)}%`, right: '' };
    case 'waiting':
    case 'starting':
      return { left: 'Installing', right: '' };
  }
  if (a.installed) return a.installed.running ? { left: 'Installed', right: port(a.installed), tone: 'ok' } : { left: 'Installed, stopped', right: port(a.installed), tone: 'muted' };
  if (a.own) return { left: 'You already have it', right: port(a.own) };
  return { left: a.license ? 'License to accept' : a.folder ? '1 question' : 'No questions', right: ready ? 'Set up' : '' };
}

// progress describes a running job; the steps are the parts of the app, then the start.
export function progress(job, app) {
  switch (job.state) {
    case 'waiting':
      return { step: 0, percent: null, text: 'Waiting for the install before it' };
    case 'downloading':
      return { step: job.part || 0, percent: percent(job), text: `Downloading, ${mb(job.done)} of ${mb(job.total)} MB` };
    case 'starting':
      return { step: app.parts.length, percent: null, text: 'Starting and waiting until it answers' };
    default:
      return { step: -1, percent: null, text: 'Removing what this install made' };
  }
}

// notes explain a suggestion that differs from the usual name or port, as long
// as the form still has these values.
export function notes(a, s, form) {
  const out = [];
  if (s.portUsedBy && form.port.trim() === String(s.port)) out.push(`The usual port is already used by ${s.portUsedBy}, so this one gets ${s.port}. Nothing changes for ${s.portUsedBy}.`);
  if (s.nameUsedBy === 'data' && form.name === s.name) out.push(`Data of an earlier ${a.name} is still on this Mac. This one starts empty, under the name ${s.name}. The old data stays.`);
  return out;
}

// formValues checks what only the browser can: the port must be a number.
export function formValues({ name, port, folder = '', license = false }) {
  const p = String(port).trim();
  if (!/^\d{1,5}$/.test(p)) return { error: { field: 'port', text: 'Use a number from 1024 to 65535.' } };
  return { values: { name: name.trim(), port: Number(p), folder, license } };
}

// A game takes the address without http://.
export const address = (host, p, game) => `${game ? '' : 'http://'}${host}:${p}`;

// finishedApps are the names of apps whose install ended well between two
// states of the task log.
export function finishedApps(before, after) {
  const ran = new Set(before.filter((t) => t.kind === 'app' && t.state === 'running').map((t) => t.id));
  return after.filter((t) => ran.has(t.id) && t.state === 'done').map((t) => t.name);
}

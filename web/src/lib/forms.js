// Shared validation mirroring the server rules (friendlier messages).
import { parsePorts } from './format.js';

export const NAME_PATTERN = '[a-z0-9][a-z0-9_\\-]{0,62}';
export const NAME_HINT = "Lowercase letters, digits, '-' and '_', at most 63 characters, starting with a letter or digit.";

const nameRe = new RegExp(`^${NAME_PATTERN}$`);
export function validName(s) {
  return nameRe.test(s);
}

// Console login (mirrors the server rules).
export const CONSOLE_USER_HINT = "Console user must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root.";

const consoleUserRe = /^[a-z_][a-z0-9_-]{0,31}$/;
export function validConsoleUser(u) {
  return consoleUserRe.test(u) && u !== 'root';
}

// checkConsoleLogin returns the wrong field and its message, or null when the
// login is acceptable.
export function checkConsoleLogin({ user, password, repeat }) {
  if (!validConsoleUser(user)) return { field: 'user', message: CONSOLE_USER_HINT };
  const n = new TextEncoder().encode(password).length;
  if (n < 8 || n > 72) return { field: 'pass', message: 'Password must be 8 to 72 bytes.' };
  if (/[\r\n\0]/.test(password)) return { field: 'pass', message: 'Password must not contain line breaks or NUL characters.' };
  if (password !== repeat) return { field: 'repeat', message: 'Passwords do not match.' };
  return null;
}

// consoleLoginError returns '' when the login is acceptable, else a message.
export function consoleLoginError(login) {
  return checkConsoleLogin(login)?.message ?? '';
}

const portNumber = (s) => (/^\d{1,5}$/.test(s) && s >= 1 && s <= 65535 ? Number(s) : 0);
const PORT = 'Enter a port number from 1 to 65535.';

// usedPorts maps "8096/tcp" to the name of the app that has the port. Stopped
// apps do not hold their ports: they are left out unless all is set.
function usedPorts(workloads, all = false) {
  const used = new Map();
  for (const w of workloads) {
    if (w.state === 'stopped' && !all) continue;
    for (const p of parsePorts(w.ports)) if (p.host) used.set(`${p.host}/${p.udp ? 'udp' : 'tcp'}`, w.composeProject || w.name);
  }
  return used;
}

function checkPorts(rows, workloads, errors) {
  const used = usedPorts(workloads);
  const wanted = rows.map((r) => portNumber(r.mac.trim().replace(/^.*:/, '')));
  const taken = new Set([...usedPorts(workloads, true).keys()].map((k) => parseInt(k, 10)).concat(wanted));
  const free = (port) => {
    do port = port < 65535 ? port + 1 : 1024;
    while (taken.has(port));
    return port;
  };
  const seen = new Set();
  const out = [];
  rows.forEach((r, i) => {
    const mac = r.mac.trim();
    const app = r.app.trim();
    if (!mac && !app) return;
    const [, ip = '', port] = /^((?:\d{1,3}\.){3}\d{1,3}:)?(\d+)$/.exec(mac) || [];
    const [, inside, proto = 'tcp'] = /^(\d+)(?:\/(tcp|udp))?$/.exec(app) || [];
    const host = port ? portNumber(port) : 0;
    const key = `${host}/${proto}`;
    if (!host) errors[`port-${i}-mac`] = PORT;
    else if (seen.has(ip + key)) errors[`port-${i}-mac`] = `Port ${host} is already in this form.`;
    else if (used.has(key)) errors[`port-${i}-mac`] = `${used.get(key)} already uses port ${host}. Choose another one, for example ${free(host)}.`;
    if (!inside || !portNumber(inside)) errors[`port-${i}-app`] = PORT;
    seen.add(ip + key);
    out.push(`${mac}:${app}`);
  });
  return out;
}

function checkFolders(rows, errors, onDevice) {
  const out = [];
  rows.forEach((r, i) => {
    const mac = r.mac.trim();
    const app = r.app.trim();
    if (!mac && !app) return;
    if (!/^(~\/|\/)[^:]+$|^[a-zA-Z0-9][\w.-]*$/.test(mac) || (onDevice && mac.startsWith('~'))) errors[`folder-${i}-mac`] = `Enter a full path, for example ${onDevice ? '/srv' : '~'}/recipes.`;
    if (!/^\/[^:]*(:(ro|rw))?$/.test(app)) errors[`folder-${i}-app`] = 'Enter a full path in the container, for example /data.';
    out.push(`${mac}:${app}`);
  });
  return out;
}

function checkVars(rows, errors) {
  const out = {};
  rows.forEach((r, i) => {
    const name = r.name.trim();
    if (!name && !r.value) return;
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) errors[`var-${i}-name`] = 'Use letters, digits and “_”, and do not start with a digit.';
    else if (Object.hasOwn(out, name)) errors[`var-${i}-name`] = `${name} is already in this form.`;
    out[name] = r.value;
  });
  return out;
}

// checkContainer turns the form for a new container into { errors, spec,
// console }. errors maps the name of a field to its message, in the order of
// the form; workloads are the known apps in the same place. A device has no home
// folder.
export function checkContainer({ image, name, restart, ports, folders, vars, login }, workloads, onDevice = false) {
  const errors = {};
  image = image.trim();
  name = name.trim();
  if (!image) errors.image = 'Enter an image, for example example/recipes:latest.';
  else if (/\s/.test(image) || image.startsWith('-')) errors.image = 'This is not an image name. Example: example/recipes:latest.';
  if (!name) errors.name = 'Enter a name for the container.';
  else if (!validName(name)) errors.name = NAME_HINT;
  else if (workloads.some((w) => w.kind === 'container' && w.name === name)) errors.name = 'There is already a container with this name.';
  const spec = { name, image, restart, ports: checkPorts(ports, workloads, errors), volumes: checkFolders(folders, errors, onDevice), env: checkVars(vars, errors) };
  const wanted = Boolean(login.user || login.password || login.repeat);
  const bad = wanted && checkConsoleLogin(login);
  if (bad) errors[`c-${bad.field}`] = bad.message;
  return { errors, spec, console: wanted ? { user: login.user, password: login.password } : undefined };
}

// portErrorRow finds the row that an error of the server about a port is about.
export function portErrorRow(rows, message) {
  const row = rows.findIndex((r) => r.mac && new RegExp(`\\b${r.mac.trim().replace(/^.*:/, '')}\\b`).test(message));
  return Math.max(row, 0);
}

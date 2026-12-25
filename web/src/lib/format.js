// Display formatting: dot as the decimal separator, binary units
// (1 GB = 1024³ B, as in macOS Activity Monitor's memory figures).

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
const DASH = '—';

function num(v, decimals) {
  const s = v.toFixed(decimals);
  return s.endsWith('.0') ? s.slice(0, -2) : s;
}

function valid(n) {
  return typeof n === 'number' && Number.isFinite(n) && n >= 0;
}

function scale(n) {
  let i = 0;
  while (n >= 1024 && i < UNITS.length - 1) {
    n /= 1024;
    i++;
  }
  return i;
}

// byteUnit is the binary unit formatBytes would use for n: its divisor and
// name ("MB"), so a set of values can share the unit of the largest one.
export function byteUnit(n) {
  const i = valid(n) ? scale(n) : 0;
  return { div: 1024 ** i, name: UNITS[i] };
}

// Under 10 one decimal ("9.1 GB"), otherwise whole numbers ("90 MB").
function amount(v) {
  return num(v, v < 10 ? 1 : 0);
}

export function formatBytes(n) {
  if (!valid(n)) return DASH;
  const i = scale(n);
  if (i === 0) return `${Math.round(n)} B`;
  return `${amount(n / 1024 ** i)} ${UNITS[i]}`;
}

// formatPair shows "used / total" in the unit of total: "9.1 / 16 GB".
export function formatPair(used, total) {
  if (!valid(used) || !valid(total)) return DASH;
  const i = scale(total);
  const d = 1024 ** i;
  return `${amount(used / d)} / ${amount(total / d)} ${UNITS[i]}`;
}

export function formatPercent(p) {
  if (!valid(p)) return DASH;
  return `${num(p, p < 10 ? 1 : 0)}%`;
}

export function percentOf(part, total) {
  return valid(part) && valid(total) && total > 0 ? (part / total) * 100 : NaN;
}

export function formatRate(bps) {
  return valid(bps) ? `${formatBytes(bps)}/s` : DASH;
}

// formatRunning is the uptime in words: "12 days".
export function formatRunning(sec) {
  if (!valid(sec)) return '';
  const say = (n, unit) => `${n} ${unit}${n === 1 ? '' : 's'}`;
  if (sec >= 86400) return say(Math.floor(sec / 86400), 'day');
  if (sec >= 3600) return say(Math.floor(sec / 3600), 'hour');
  return sec >= 60 ? say(Math.floor(sec / 60), 'minute') : 'less than a minute';
}

// parsePorts turns docker-style port strings ("0.0.0.0:8096->8096/tcp",
// "7359/udp") into unique entries; host is the published port or null. A UDP
// port is never a web page.
export function parsePorts(ports) {
  const out = [];
  const seen = new Set();
  for (const raw of ports || []) {
    const m = /^(?:.*:)?(\d+)->(.+)$/.exec(raw);
    const host = m ? Number(m[1]) : null;
    const container = m ? m[2] : raw;
    const key = `${host}|${container}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({ host, container, udp: container.endsWith('/udp'), label: host ? `${host} → ${container}` : container });
  }
  return out;
}

export const KIND_LABEL = { container: 'container', machine: 'Linux machine', vm: 'VM' };

export const STATE_LABEL = {
  running: 'running',
  stopped: 'stopped',
  starting: 'starting',
  paused: 'paused',
  unknown: 'unknown',
};

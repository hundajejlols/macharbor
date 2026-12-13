// Shared validation mirroring the server rules (friendlier messages).
export const NAME_PATTERN = '[a-z0-9][a-z0-9_\\-]{0,62}';
export const NAME_HINT = "Lowercase letters, digits, '-' and '_', at most 63 characters, starting with a letter or digit.";

const nameRe = new RegExp(`^${NAME_PATTERN}$`);
export function validName(s) {
  return nameRe.test(s);
}

const portRe = /^(\d{1,5}:)?\d{1,5}(:\d{1,5})?(\/(tcp|udp))?$|^(\d{1,3}(\.\d{1,3}){3}:)\d{1,5}:\d{1,5}(\/(tcp|udp))?$/;
export function validPort(s) {
  return portRe.test(s);
}

// buildSpec turns form rows into a ContainerSpec; returns {spec} or {error}.
export function buildSpec({ name, image, restart, ports, env, volumes }) {
  name = name.trim();
  image = image.trim();
  if (!validName(name)) return { error: `Invalid name. ${NAME_HINT}` };
  if (!image || /\s/.test(image) || image.startsWith('-')) return { error: 'Enter a valid image name, e.g. nginx:latest.' };
  const p = ports.map((r) => r.value.trim()).filter(Boolean);
  const bad = p.find((x) => !validPort(x));
  if (bad) return { error: `Invalid port “${bad}”. Use the host:container format, e.g. 8080:80.` };
  const envObj = {};
  for (const r of env) {
    const k = r.key.trim();
    if (!k && !r.value) continue;
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) return { error: `Invalid variable name “${k}”.` };
    envObj[k] = r.value;
  }
  const v = volumes.map((r) => r.value.trim()).filter(Boolean);
  const badVol = v.find((x) => !x.includes(':'));
  if (badVol) return { error: `Invalid volume “${badVol}”. Use the /host/path:/container/path format.` };
  return { spec: { name, image, ports: p, env: envObj, volumes: v, restart } };
}

// Console login (mirrors the server rules).
export const CONSOLE_USER_HINT = "Console user must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root.";

const consoleUserRe = /^[a-z_][a-z0-9_-]{0,31}$/;
export function validConsoleUser(u) {
  return consoleUserRe.test(u) && u !== 'root';
}

// consoleLoginError returns '' when the login is acceptable, else a message.
export function consoleLoginError({ user, password, repeat }) {
  if (!validConsoleUser(user)) return CONSOLE_USER_HINT;
  const n = new TextEncoder().encode(password).length;
  if (n < 8 || n > 72) return 'Password must be 8 to 72 bytes.';
  if (/[\r\n\0]/.test(password)) return 'Password must not contain line breaks or NUL characters.';
  if (password !== repeat) return 'Passwords do not match.';
  return '';
}

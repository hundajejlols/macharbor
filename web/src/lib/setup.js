// Logic of the first-run setup (routes/Setup.svelte).

const MIN_PASSWORD = 10; // characters, as internal/auth
const MAX_PASSWORD_BYTES = 72;

// codeFromHash reads the one-time code from the link printed in the terminal.
export function codeFromHash(hash) {
  try {
    return decodeURIComponent(String(hash || '').replace(/^#/, ''));
  } catch {
    return '';
  }
}

// accountError explains what is wrong with the account, '' when nothing is.
export function accountError({ username, password, repeat }) {
  if (!username.trim()) return 'Enter a username.';
  if ([...password].length < MIN_PASSWORD) return `The password needs at least ${MIN_PASSWORD} characters.`;
  if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) return 'The password is too long.';
  if (password !== repeat) return 'The passwords do not match.';
  return '';
}

// defaultAccess is the preselected answer to "also over Tailscale?". Someone
// who opened the setup over Tailscale would otherwise lock themselves out.
export function defaultAccess({ tailscaleFlag, viaTailscale }) {
  return tailscaleFlag ?? Boolean(viaTailscale);
}

export function engineView(engine) {
  if (engine?.available) return { ok: true, download: false, text: 'OrbStack is installed and running.' };
  const reason = engine?.reason || 'OrbStack is not ready';
  return { ok: false, download: reason === 'OrbStack is not installed', text: reason + '.' };
}

// panelURLs lists the addresses that will work, each with a note on where.
export function panelURLs(urls, allowTailscale) {
  return urls
    .filter((u) => allowTailscale || !u.tailscale)
    .map((u) => ({ url: u.url, note: u.tailscale ? 'over Tailscale' : isLocalhost(u.url) ? 'only on the Mac itself' : '' }));
}

function isLocalhost(url) {
  return ['localhost', '127.0.0.1', '[::1]'].includes(new URL(url).hostname);
}

// waitForPanel polls until the normal server answers: it wants a login (401),
// while the setup answers 409 or 503 and a restarting server not at all.
export async function waitForPanel(me, { tries = 60, sleep = (ms) => new Promise((r) => setTimeout(r, ms)) } = {}) {
  for (let i = 0; i < tries; i++) {
    try {
      await me();
      return true;
    } catch (e) {
      if (e.status === 401) return true;
    }
    await sleep(1000);
  }
  return false;
}

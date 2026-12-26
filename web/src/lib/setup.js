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

const CODE_KEY = 'mhb-setup-code';

// keepCode keeps the code in this tab, so a reload does not lose it. It returns
// the code to use; null forgets it, when the account exists or it is wrong.
export function keepCode(code, box) {
  try {
    const tab = box || sessionStorage; // the browser may refuse it
    if (code === null) tab.removeItem(CODE_KEY);
    else if (code) tab.setItem(CODE_KEY, code);
    else return tab.getItem(CODE_KEY) || '';
  } catch {
    // no storage: the user copies the link again
  }
  return code || '';
}

// accountError explains what is wrong with the account and in which field
// (user, pass or repeat), null when nothing is.
export function accountError({ username, password, repeat }) {
  if (!username.trim()) return { field: 'user', text: 'Enter a username.' };
  if ([...password].length < MIN_PASSWORD) return { field: 'pass', text: `The password needs at least ${MIN_PASSWORD} characters.` };
  if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) return { field: 'pass', text: 'The password is too long.' };
  if (password !== repeat) return { field: 'repeat', text: 'The passwords do not match.' };
  return null;
}

// What everybody tries first, alone or with digits and signs around it.
const COMMON = ['password', 'passwort', 'passw', 'pass', 'qwerty', 'qwertyuiop', 'qwertyuiopasdf', 'qwertz', 'azerty', 'asdfghjkl', 'abcdefghij', 'letmein', 'welcome', 'iloveyou', 'admin', 'administrator', 'changeme', 'default', 'secret', 'macharbor', 'homeserver', 'server', 'macmini'];
const LOOKS_LIKE = { '@': 'a', 0: 'o', 1: 'i', 3: 'e', 4: 'a', 5: 's', $: 's' };

function easyToGuess(password) {
  const text = password.toLowerCase();
  if (new Set(text).size < 5) return true; // also abcabcabc
  const word = text.replace(/^[^a-z]+|[^a-z]+$/g, '').replace(/[@01345$]/g, (c) => LOOKS_LIKE[c]);
  return /^\d+\W?$/.test(text) || COMMON.includes(word);
}

// passwordStrength describes a new password: level 0 (empty) to 3 (strong).
export function passwordStrength(password) {
  const n = [...password].length;
  if (!n) return { level: 0, text: `At least ${MIN_PASSWORD} characters.` };
  if (n < MIN_PASSWORD) return { level: 1, text: `Too short: ${n} of ${MIN_PASSWORD} characters.` };
  if (easyToGuess(password)) return { level: 1, text: 'Easy to guess. Try a few words that do not belong together.' };
  const kinds = [/[a-z]/, /[A-Z]/, /\d/, /[^a-zA-Z0-9]/].filter((r) => r.test(password)).length;
  if (n >= 14 || kinds >= 3) return { level: 3, text: 'Strong password.' };
  return { level: 2, text: 'Good enough. A longer one is stronger.' };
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
// while the setup answers 409 or 503 and a restarting server not at all. With
// fresh, an answer to the current session is still the server that is stopping.
export async function waitForPanel(me, { fresh = false, tries = 60, sleep = (ms) => new Promise((r) => setTimeout(r, ms)) } = {}) {
  for (let i = 0; i < tries; i++) {
    try {
      await me();
      if (!fresh) return true;
    } catch (e) {
      if (e.status === 401) return true;
    }
    await sleep(1000);
  }
  return false;
}

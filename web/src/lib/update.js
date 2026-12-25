// Helpers for the "new version available" badge in the top bar.

const RELEASE_PAGE_PREFIX = 'https://github.com/hundajejlols/macharbor/releases/';

// The top bar re-reads /api/update this often; the server answers from memory.
export const REFRESH_MS = 60 * 60 * 1000;

// badgeText returns "⬆ 0.1.5 available" when a newer release exists, what is
// left to do once it is installed, else "".
export function badgeText(status) {
  if (!status?.enabled || !status.available || !status.latest) return '';
  const latest = String(status.latest).replace(/^v/, '');
  if (isInstalled(status)) return `⟳ Restart to use ${latest}`;
  if (status.state === 'restarting') return '⟳ Restarting…';
  return `⬆ ${latest} available`;
}

// badgeShort is badgeText for phones, where the version does not fit.
export function badgeShort(status) {
  if (!badgeText(status)) return '';
  if (isInstalled(status)) return 'Restart';
  return status.state === 'restarting' ? 'Restarting…' : 'Update';
}

// safeReleaseURL returns url only when it is a MacHarbor release page.
export function safeReleaseURL(url) {
  return typeof url === 'string' && url.startsWith(RELEASE_PAGE_PREFIX) ? url : '';
}

// The steps of an install: the server's state and its label.
export const STEPS = [
  ['downloading', 'Downloading'],
  ['verifying', 'Verifying'],
  ['installing', 'Installing'],
];

const stepIndex = (state) => STEPS.findIndex(([s]) => s === state);

// isRunning tells whether the server is busy with an install or the restart.
export function isRunning(status) {
  return stepIndex(status?.state) >= 0 || status?.state === 'restarting';
}

// isInstalled tells whether an installed update waits for the user's restart.
export function isInstalled(status) {
  return status?.state === 'installed';
}

// stepState returns 'done', 'current' or 'todo' for one step of STEPS.
export function stepState(status, step) {
  const at = stepIndex(status?.state);
  const diff = stepIndex(step) - at;
  if (at < 0 || diff > 0) return 'todo';
  return diff === 0 ? 'current' : 'done';
}

// requestUpdate asks the server to install tag and returns the new status.
// An update that another tab started is joined instead of reported as an error.
export async function requestUpdate(api, tag) {
  try {
    return await api.startUpdate(tag);
  } catch (e) {
    if (e.status !== 409) throw e;
    const status = await api.update();
    if (isRunning(status) || isInstalled(status)) return status;
    throw e;
  }
}

// After the restart every session is gone and this page still runs the old
// panel. The tab remembers the update, reloads, and the login screen can then
// say why the user has to sign in again.
const UPDATED_KEY = 'macharbor.updated';
const RELEASE_TAG = /^v\d+\.\d+\.\d+$/;

// tabStorage is this tab's storage, or null when the browser blocks it.
function tabStorage() {
  try {
    return globalThis.sessionStorage ?? null;
  } catch {
    return null;
  }
}

export function rememberUpdate(tag, storage = tabStorage()) {
  if (!RELEASE_TAG.test(tag)) return;
  try {
    storage.setItem(UPDATED_KEY, tag);
  } catch {
    // the login screen then only says that the session has expired
  }
}

// updatedTo returns the remembered version ("0.2.1"), or "".
export function updatedTo(storage = tabStorage()) {
  try {
    const tag = storage.getItem(UPDATED_KEY);
    return RELEASE_TAG.test(tag) ? tag.slice(1) : '';
  } catch {
    return '';
  }
}

export function forgetUpdate(storage = tabStorage()) {
  try {
    storage.removeItem(UPDATED_KEY);
  } catch {
    // nothing was remembered
  }
}

// panelIsStale tells whether the server was updated since this page was
// loaded, so the page still runs the panel of the old version.
export function panelIsStale(loadedVersion, serverVersion) {
  return Boolean(loadedVersion && serverVersion && loadedVersion !== serverVersion);
}

const POLL_MS = 1000;
const LATE_MS = 60 * 1000;
const ANSWER_MS = 5000;

// loadStatus reads the update status, but does not wait forever for a server
// that accepts the connection and then does not answer.
export function loadStatus(api, timeout = ANSWER_MS) {
  return api.update({ signal: AbortSignal.timeout(timeout) });
}

// createWatcher follows a running update: it loads the status every second and
// passes it to onstatus, until the update is installed or has failed, or from
// the user's restart until the server is back. While the server restarts
// it keeps trying; onlate(true) is called when there was no answer for a
// minute, and onlate(false) when one comes after all. A 401 ends it: the
// server is back and the App handles the rest.
export function createWatcher({
  load,
  onstatus,
  onlate,
  storage,
  now = Date.now,
  later = (fn, ms) => setTimeout(fn, ms),
  cancel = (timer) => clearTimeout(timer),
}) {
  let run = null; // the current run; an answer for an older one is ignored
  let timer;

  function stop() {
    run = null;
    cancel(timer);
  }

  function start() {
    if (run) return;
    const me = (run = {});
    let answered = now();
    let late = false;

    const schedule = () => (timer = later(tick, POLL_MS));
    async function tick() {
      let status;
      try {
        status = await load();
      } catch (e) {
        if (run !== me) return;
        if (e.status === 401) {
          run = null;
          return;
        }
        if (!late && now() - answered >= LATE_MS) {
          late = true;
          // The user may now go back to the old version, so a later login
          // screen must not say that MacHarbor was updated.
          forgetUpdate(storage);
          onlate(true);
        }
        schedule();
        return;
      }
      if (run !== me) return;
      answered = now();
      if (late) {
        late = false;
        onlate(false);
      }
      // Only now is it certain that the new version is about to run.
      if (status.state === 'restarting') rememberUpdate(status.latest, storage);
      if (isRunning(status)) schedule();
      else run = null;
      onstatus(status);
    }
    schedule();
  }

  return { start, stop };
}

// plainNotes takes the Markdown signs out of the release notes, which are shown
// as plain text.
export function plainNotes(notes) {
  return String(notes || '')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/\*\*(\S(?:.*?\S)?)\*\*/g, '$1')
    .replace(/\[([^\]\n]+)\]\((https?:[^)\s]+)\)/g, '$1 ($2)')
    .trim();
}

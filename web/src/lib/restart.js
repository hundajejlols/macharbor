// Logic of the restart test (routes/Restart.svelte).

export const RESTART_PATH = '/restart';

// The token is a secret that shows the result without a login: the restart
// ends all sessions. It stays in the address, so the page survives a reload.
export const restartURL = (token) => `${RESTART_PATH}#${token}`;
export const tokenFromHash = (hash) => String(hash || '').replace(/^#/, '');

export const SLOW_S = 45; // the Mac still answers: something keeps it
export const LONG_S = 240; // it does not answer yet

// phase tells what the page shows. view is the last answer or null, down that
// the Mac does not answer now, waited the seconds since the page was opened.
export function phase({ view, down, missing, waited }) {
  if (missing) return 'missing';
  if (view?.error) return 'error';
  if (view?.state === 'back') return 'back';
  if (down) return waited > LONG_S ? 'long' : 'down';
  return waited > SLOW_S ? 'stuck' : 'going';
}

export function itemStatus(it) {
  switch (it.state) {
    case 'running':
      return { icon: 'check', text: 'Running' };
    case 'worked':
      return { icon: 'check', text: 'Worked' };
    case 'starting':
      return { icon: 'clock', text: 'Starting' };
    case 'failed':
      return { icon: 'close', text: 'Not running', detail: it.why || '' };
    default:
      return { icon: 'minus', text: 'Not turned on', detail: it.why || '' };
  }
}

export function summary(view) {
  const failed = view.items?.filter((it) => it.state === 'failed').length || 0;
  if (!view.done) return 'MacHarbor is back. The rest needs a moment.';
  if (failed) return failed === 1 ? 'One thing did not come back.' : `${failed} things did not come back.`;
  return `Everything that is turned on came back${view.seconds ? `, ${took(view.seconds)} after the click` : ''}.`;
}

function took(s) {
  if (s < 60) return `${s} seconds`;
  const min = Math.round(s / 60);
  return min === 1 ? 'about a minute' : `about ${min} minutes`;
}

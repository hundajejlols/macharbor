// Logic of the list of programs (components/Programs.svelte).

export const ABOUT = {
  homebrew: { what: 'Needed for the other programs here. Start with it.', info: 'About 163 MB. Needs your Mac password once, on the Mac.' },
  orbstack: { what: 'Runs containers and Linux machines.', info: 'Recommended. About 380 MB.' },
  tailscale: { what: 'Reach this Mac safely when you are away from home.', info: 'About 23 MB. Needs your Mac password and a free Tailscale account.' },
  tart: { what: 'Runs macOS and Linux virtual machines.', info: 'About 24 MB.' },
  qemu: { what: 'Virtual machines from your own disk images and ISO files.', info: 'About 26 packages, the largest has 112 MB.' },
};

const BUSY = ['waiting', 'downloading', 'checking', 'installing'];

// Not the ones that are installed and wait for their first steps.
export const stillInstalling = (list) => list.filter((p) => BUSY.includes(p.state) || (p.state === 'needs' && p.need === 'password'));

// Also when this Mac can never have Homebrew: then nothing waits for it.
export const homebrewReady = (list) => list.some((p) => p.id === 'homebrew' && ['installed', 'unavailable'].includes(p.state));

export const locked = (p, list) => p.id !== 'homebrew' && p.state === 'missing' && !p.link && !homebrewReady(list);

export const waiting = (list) => list.filter((p) => p.state === 'missing' && !p.link);

export const canDownloadAll = (list) => homebrewReady(list) && waiting(list).length > 1;

// status is the line below the name; icon is a name for Icon.svelte.
export function status(p, list) {
  if (locked(p, list)) return { icon: 'lock', text: 'Install Homebrew first', detail: '' };
  switch (p.state) {
    case 'installed':
      return { icon: 'check', text: 'Installed', detail: '' };
    case 'waiting':
      return { icon: 'clock', text: 'Waiting for its turn', detail: '' };
    case 'downloading':
      return { icon: 'download', text: 'Downloading', detail: '' };
    case 'checking':
      return { icon: 'shield', text: 'Checking the signature', detail: '' };
    case 'installing':
      return { icon: 'refresh', text: 'Installing', detail: 'This can take a few minutes' };
    case 'needs':
      return { icon: 'alert', text: 'Needs you on the Mac', detail: '' };
    case 'failed':
      return { icon: 'close', text: 'Failed', detail: p.error || '' };
    case 'unavailable':
      return { icon: 'blocked', text: 'Not available on this Mac', detail: p.error || '' };
    default:
      return { icon: '', text: '', detail: '' };
  }
}

// action is the button of a row, null when there is nothing to do.
export function action(p, list) {
  if (p.final) return null; // only root could stop the installer now
  if (BUSY.includes(p.state)) return { do: 'cancel', label: 'Cancel', disabled: false };
  if (p.state === 'needs') return { do: 'cancel', label: p.need === 'setup' ? 'Skip for now' : 'Cancel', disabled: false };
  if (p.state === 'failed') return { do: 'install', label: 'Try again', disabled: false };
  if (p.state !== 'missing') return null;
  if (p.link) return { link: p.link, label: 'Open the download page' };
  return { do: 'install', label: 'Download', disabled: locked(p, list) };
}

const mb = (n) => Math.round(n / 1e6);

function timeLeft(seconds) {
  const s = Math.max(1, Math.ceil(seconds));
  return s < 60 ? `${s} s` : `${Math.ceil(s / 60)} min`;
}

// progress describes a moving row; percent is null when the end is not known.
export function progress(p, bytesPerSecond) {
  if (!['downloading', 'checking', 'installing'].includes(p.state)) return null;
  const { done = 0, total = 0 } = p;
  const percent = total ? Math.min(100, Math.round((done / total) * 100)) : null;
  if (p.unit === 'packages') return { percent, left: total ? `${done} of ${total} packages` : '', right: '' };
  if (p.unit !== 'bytes') return { percent: null, left: '', right: '' };
  const right = bytesPerSecond > 0 && total ? `${mb(bytesPerSecond) || '< 1'} MB/s, about ${timeLeft((total - done) / bytesPerSecond)} left` : '';
  return { percent, left: total ? `${mb(done)} of ${mb(total)} MB` : done ? `${mb(done)} MB` : '', right };
}

// speed in bytes per second, from samples { at (ms), done }, oldest first.
export function speed(samples) {
  const first = samples[0];
  const last = samples.at(-1);
  return last && last.at > first.at ? ((last.done - first.done) / (last.at - first.at)) * 1000 : 0;
}

export function summary(list) {
  const n = (...states) => list.filter((p) => states.includes(p.state)).length;
  const parts = [`${n('installed')} of ${list.length} ready`];
  if (n('needs')) parts.push(`${n('needs')} need${n('needs') === 1 ? 's' : ''} you`);
  if (n('failed')) parts.push(`${n('failed')} failed`);
  return `${parts.join(', ')}.${n(...BUSY) ? ' You can close this page; installing goes on.' : ''}`;
}

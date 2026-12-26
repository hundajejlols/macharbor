// Logic of the step "Server" (components/ServerSetup.svelte).

const PASSWORD = 'password'; // as root, asked for once on the Mac
const HAND = 'hand'; // a switch that macOS lets only the user touch

export const GROUPS = ['Stays on', 'Updates', 'Reach it from another computer', 'Comes back by itself'];

export const ABOUT = {
  sleep: {
    group: 0, way: PASSWORD, name: 'Never sleep', ask: 'Stop this Mac from sleeping?',
    icon: 'M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5zM4 4l16 16',
    does: 'The Mac stays awake, day and night. The display may still turn off.',
    why: 'A sleeping Mac answers nobody.',
    cost: 'A little more electricity.',
  },
  power: {
    group: 0, way: PASSWORD, name: 'Start again after a power failure', ask: 'Start again after a power failure?',
    icon: 'M12 3v9M7 6.5a8 8 0 1 0 10 0',
    does: 'When the power comes back, the Mac turns itself on.',
    why: 'So a short power cut does not leave it off until you notice.',
    cost: 'Nothing.',
  },
  plug: {
    group: 0, way: PASSWORD, name: 'Start when power is connected', ask: 'Start as soon as power is connected?',
    icon: 'M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0zM12 17v4',
    does: 'Plugging the Mac in turns it on, without pressing the button. Also after a power failure.',
    why: 'You can restart it by switching a smart plug off and on.',
    cost: 'It also starts when you only meant to plug it in.',
  },
  saver: {
    group: 0, name: 'Screen saver off', ask: 'Turn the screen saver off?',
    icon: 'M3 5h18v12H3zM8 21h8M12 17v4',
    does: 'The screen saver never starts.',
    why: 'It locks the screen, which gets in the way of remote desktop.',
    cost: 'Someone at the Mac may find it unlocked.',
  },
  updates: {
    group: 1, way: PASSWORD, name: 'macOS updates wait for you', ask: 'Let macOS updates wait for you?',
    icon: 'M19 8a8 8 0 0 0-14.5 2M5 16a8 8 0 0 0 14.5-2M19 3.5V8h-4.5M5 20.5V16h4.5',
    does: 'Updates download, but do not install by themselves. Security fixes still install.',
    why: 'An update restarts the Mac in the middle of the night.',
    cost: 'You have to install big updates yourself.',
  },
  ssh: {
    group: 2, way: PASSWORD, name: 'SSH (terminal from another computer)', ask: 'Turn on SSH?',
    icon: 'M4 7l5 5-5 5M12 17h8',
    does: 'You can open a terminal on this Mac from another computer.',
    why: 'It is the way in when the panel does not answer.',
    cost: 'Anyone on your network can try to log in, so your Mac password must be strong.',
  },
  share: {
    group: 2, way: HAND, name: 'Screen Sharing (remote desktop)', ask: 'Turn on remote desktop?',
    icon: 'M3 4h13v10H3zM11 10h10v10H11z',
    does: 'You see and control this Mac’s screen from another computer.',
    why: 'Some things, like macOS windows, can only be clicked there.',
    cost: 'Anyone on your network can try to log in, so your Mac password must be strong. You switch it on yourself, because Apple does not let apps do it.',
    steps: ['We opened Sharing in System Settings on the Mac.', 'Switch on Screen Sharing.', 'Type your Mac password there, not here.'],
  },
  auto: {
    group: 3, way: HAND, name: 'Log in automatically after a restart', ask: 'Log in automatically after a restart?',
    icon: 'M13 4h6v16h-6M4 12h11M11 8l4 4-4 4',
    does: 'After a restart the Mac goes straight to your desktop.',
    why: 'Without it, your apps and MacHarbor wait until someone logs in.',
    cost: 'Whoever has the Mac in their hands gets in.',
    steps: ['We opened Users & Groups on the Mac.', 'Next to “Automatically log in as”, choose your name.', 'Type your Mac password there, not here. macOS asks for it twice.'],
  },
  apps: {
    group: 3, name: 'OrbStack and Tailscale start at login', ask: 'Start OrbStack and Tailscale at login?',
    icon: 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z',
    does: 'MacHarbor opens both when it starts at login.',
    why: 'Your containers run, and you can reach the Mac from away.',
    cost: 'They use some memory all the time.',
  },
};

const FILEVAULT_STEPS = ['We opened Privacy & Security on the Mac. Choose FileVault and turn it off.', 'Wait until macOS finishes decrypting.'];

const MOVING = ['waiting', 'applying', 'needs'];

export const isSet = (it) => it.state === 'set' || it.state === 'done';
// stillOn: also while an undo is on its way or has failed.
export const stillOn = (it) => isSet(it) || Boolean(it.undo) && [...MOVING, 'failed'].includes(it.state);
const possible = (it) => it.state !== 'unavailable';

// blocked: automatic login does not work with an encrypted disk, and
// MacHarbor never turns the encryption off.
export const blocked = (it, view) => it.id === 'auto' && view.fileVault && !stillOn(it);

export const moving = (view) => view.items.some((it) => MOVING.includes(it.state));

// askable are the questions of Advanced.
export const askable = (view) => view.items.filter((it) => possible(it) && !stillOn(it) && !MOVING.includes(it.state));

// express is what one click changes.
export const express = (view) => askable(view).filter((it) => !blocked(it, view)).map((it) => it.id);

const needsPassword = (ids) => ids.some((id) => ABOUT[id].way === PASSWORD);
const byHand = (ids) => ids.filter((id) => ABOUT[id].way === HAND).length;

export function expressText(ids) {
  if (!ids.length) return 'Nothing to do here.';
  const hands = byHand(ids);
  return `One click here${needsPassword(ids) ? ', one password on the Mac' : ''}${hands ? `, then ${hands === 1 ? 'one switch' : 'two switches'} only you can turn on` : ''}.`;
}

export function summaryText(ids) {
  if (!ids.length) return 'You answered no to everything.';
  const hands = byHand(ids);
  return [
    needsPassword(ids) ? 'macOS will ask for your password once, on the Mac’s screen.' : '',
    hands ? (hands === 1 ? 'Then one step is yours.' : `Then ${hands} steps are yours.`) : '',
  ].filter(Boolean).join(' ');
}

// warning is what the user should know before these changes.
export function warning(ids) {
  return [
    ids.includes('ssh') || ids.includes('share') ? 'With SSH or Screen Sharing, devices in your network can try to log in, so your Mac password must be strong.' : '',
    ids.includes('auto') ? 'With automatic login, whoever has the Mac in their hands gets in.' : '',
  ].filter(Boolean).join(' ');
}

// how tells who makes a change.
export function how(it, view) {
  if (!possible(it)) return { text: 'not on this Mac', tone: 'off' };
  if (stillOn(it)) return { text: 'already set', tone: 'off' };
  if (blocked(it, view)) return { text: 'stays off', tone: 'off' };
  const { way } = ABOUT[it.id];
  if (way === HAND) return { text: 'you, on the Mac', tone: 'hand' };
  return { text: way === PASSWORD ? 'Mac password' : 'automatic', tone: '' };
}

export function hint(id) {
  const { way } = ABOUT[id];
  if (way === HAND) return 'You will do this one on the Mac. We open the right window.';
  return way === PASSWORD ? 'Needs your Mac password, asked once for all such changes.' : 'No password needed.';
}

// What to do to put a switch back.
const UNDO_STEPS = {
  share: ['We opened Sharing in System Settings on the Mac.', 'Switch off Screen Sharing.'],
  auto: ['We opened Users & Groups on the Mac.', 'Next to “Automatically log in as”, choose Off.'],
};

export const steps = (it, view) => (it.undo ? UNDO_STEPS[it.id] : [...(blocked(it, view) ? FILEVAULT_STEPS : []), ...(ABOUT[it.id].steps || [])]);

// status is the line below the name; icon is a name for Icon.svelte.
export function status(it, view) {
  switch (it.state) {
    case 'waiting':
      return { icon: 'clock', text: 'Waiting', detail: '' };
    case 'applying':
      return { icon: 'refresh', text: it.undo ? 'Putting back' : 'Applying', detail: '' };
    case 'done':
      return { icon: 'check', text: 'Done', detail: '' };
    case 'undone':
      return { icon: 'check', text: 'Back to how it was', detail: '' };
    case 'set':
      return { icon: 'check', text: 'Already set', detail: '' };
    case 'needs':
      return { icon: 'alert', text: 'Needs you on the Mac', detail: it.why || '' };
    case 'failed':
      return { icon: 'close', text: 'Failed', detail: it.why || '' };
    case 'unavailable':
      return { icon: 'blocked', text: 'Not available on this Mac', detail: it.why || '' };
    default:
      return { icon: 'minus', text: 'Left as it is', detail: blocked(it, view) ? 'FileVault is on' : '' };
  }
}

export function progress(view) {
  const n = (...states) => view.items.filter((it) => states.includes(it.state)).length;
  const parts = [`${n('done', 'set', 'undone')} done`];
  if (n('waiting', 'applying')) parts.push(`${n('waiting', 'applying')} to go`);
  if (n('needs')) parts.push(`${n('needs')} needs you`);
  if (n('failed')) parts.push(`${n('failed')} failed`);
  return `${parts.join(', ')}.`;
}

// again lists what "Try again" repeats: everything that failed in the same
// password window, so macOS asks only once more.
export function again(id, view) {
  const undo = Boolean(view.items.find((it) => it.id === id).undo);
  const same = (it) => it.state === 'failed' && ABOUT[it.id].way === PASSWORD && Boolean(it.undo) === undo;
  return ABOUT[id].way === PASSWORD ? view.items.filter(same).map((it) => it.id) : [id];
}

// undoable are the settings that MacHarbor has changed and can put back.
export const undoable = (view) => view.items.filter((it) => it.before !== undefined && stillOn(it) && !MOVING.includes(it.state));

// lost are the settings that MacHarbor made and something turned off since,
// for example an update of macOS. Automatic login cannot come back while the
// disk is encrypted.
export const lost = (view) => view.items.filter((it) => it.reset && !blocked(it, view));

// wasBefore describes the value that undo goes back to.
export function wasBefore({ id, before }) {
  if (id === 'sleep') return `slept after ${before} min`;
  if (id === 'saver') return before ? `started after ${Math.max(1, Math.round(before / 60))} min` : 'as macOS decides';
  if (id === 'updates') return 'your earlier choice';
  if (before === 'failure') return 'only after a power failure';
  return 'off';
}

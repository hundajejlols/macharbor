import { describe, expect, it } from 'vitest';
import { action, canDownloadAll, homebrewReady, progress, speed, status, summary, stillInstalling } from './programs.js';

const p = (id, state, more = {}) => ({ id, name: id, state, ...more });
const none = ['homebrew', 'orbstack', 'tailscale', 'tart', 'qemu'].map((id) => p(id, 'missing'));
const withBrew = [p('homebrew', 'installed'), ...none.slice(1)];

describe('the list before and after Homebrew', () => {
  it('locks everything else', () => {
    expect(homebrewReady(none)).toBe(false);
    expect(action(none[0], none)).toMatchObject({ do: 'install', label: 'Download', disabled: false });
    expect(action(none[1], none)).toMatchObject({ do: 'install', disabled: true });
    expect(status(none[1], none).text).toBe('Install Homebrew first');
    expect(canDownloadAll(none)).toBe(false);
  });
  it('unlocks it', () => {
    expect(action(withBrew[1], withBrew)).toMatchObject({ do: 'install', disabled: false });
    expect(status(withBrew[1], withBrew).text).toBe('');
    expect(canDownloadAll(withBrew)).toBe(true);
    expect(canDownloadAll([withBrew[0], none[1]])).toBe(false); // its own button is enough
  });
  it('shows what cannot be installed here, or only by hand', () => {
    const intel = [p('homebrew', 'unavailable', { error: 'It needs a Mac with Apple silicon.' }), p('orbstack', 'missing', { link: 'https://x' })];
    expect(status(intel[0], intel)).toMatchObject({ text: 'Not available on this Mac', detail: 'It needs a Mac with Apple silicon.' });
    expect(action(intel[0], intel)).toBe(null);
    expect(action(intel[1], intel)).toEqual({ link: 'https://x', label: 'Open the download page' });
    expect(status(intel[1], intel).text).toBe('');
    // Nothing waits for a Homebrew that can never come.
    const old = [intel[0], p('tart', 'missing')];
    expect(action(old[1], old)).toMatchObject({ do: 'install', disabled: false });
    expect(homebrewReady(old)).toBe(true);
    expect(homebrewReady([])).toBe(false);
  });
});

describe('a running install', () => {
  it('has the right button', () => {
    for (const s of ['waiting', 'downloading', 'checking', 'installing']) expect(action(p('tart', s), withBrew).label).toBe('Cancel');
    expect(action(p('orbstack', 'needs', { need: 'setup' }), withBrew).label).toBe('Skip for now');
    expect(action(p('tailscale', 'needs', { need: 'password' }), withBrew).label).toBe('Cancel');
    expect(action(p('tart', 'failed'), withBrew).label).toBe('Try again');
    expect(action(p('tart', 'installed'), withBrew)).toBe(null);
    expect(action(p('homebrew', 'installing', { final: true }), none)).toBe(null); // only root could stop it
  });
  it('shows only real numbers', () => {
    const mb = 1e6;
    expect(progress(p('x', 'downloading', { unit: 'bytes', done: 50 * mb, total: 200 * mb }), 10 * mb)).toEqual({
      percent: 25,
      left: '50 of 200 MB',
      right: '10 MB/s, about 15 s left',
    });
    expect(progress(p('x', 'downloading', { unit: 'bytes', done: 0, total: 1200 * mb }), 5 * mb).right).toBe('5 MB/s, about 4 min left');
    expect(progress(p('x', 'downloading', { unit: 'bytes', done: 50 * mb }), 0)).toEqual({ percent: null, left: '50 MB', right: '' });
    expect(progress(p('x', 'downloading', { unit: 'packages', done: 13, total: 26 }), 0)).toEqual({ percent: 50, left: '13 of 26 packages', right: '' });
    expect(progress(p('x', 'installing'), 0)).toEqual({ percent: null, left: '', right: '' });
    expect(progress(p('x', 'waiting'), 0)).toBe(null);
  });
  it('measures the speed over the last answers', () => {
    expect(speed([])).toBe(0);
    expect(speed([{ at: 0, done: 0 }])).toBe(0);
    expect(speed([{ at: 1000, done: 100 }, { at: 3000, done: 300 }])).toBe(100);
  });
});

describe('summary', () => {
  it('counts', () => {
    expect(summary(withBrew)).toBe('1 of 5 ready.');
    expect(summary([withBrew[0], p('a', 'downloading'), p('b', 'needs'), p('c', 'failed')])).toBe(
      '1 of 4 ready, 1 needs you, 1 failed. You can close this page; installing goes on.',
    );
    expect(summary([p('a', 'needs'), p('b', 'needs')])).toBe('0 of 2 ready, 2 need you.');
  });
});

it('an installed program that waits for its first steps is not still installing', () => {
  const list = [p('homebrew', 'installed'), p('orbstack', 'needs', { need: 'setup' }), p('tailscale', 'needs', { need: 'password' }), p('tart', 'failed'), p('qemu', 'waiting')];
  expect(stillInstalling(list).map((x) => x.id)).toEqual(['tailscale', 'qemu']);
});

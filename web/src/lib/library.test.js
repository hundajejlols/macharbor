import { describe, expect, it } from 'vitest';
import { address, finishedApps, footer, formValues, matchesApp, notes, progress, shelves } from './library.js';

const app = (over) => ({ id: 'jellyfin', name: 'Jellyfin', category: 'Films and music', what: 'Watch your own films.', size: 420e6, ...over });

describe('shelves', () => {
  const apps = [app(), app({ id: 'k', name: 'Uptime Kuma', category: 'Home network', what: 'Tells you when a site is down.' }), app({ id: 'n', name: 'Navidrome', what: 'Music.' })];
  it('groups by purpose in the order of the list', () => {
    expect(shelves(apps, '').map((s) => [s.name, s.apps.length])).toEqual([['Films and music', 2], ['Home network', 1]]);
  });
  it('searches name, purpose and category', () => {
    expect(shelves(apps, ' FILMS ')[0].apps.map((a) => a.id)).toEqual(['jellyfin', 'n']);
    expect(matchesApp(apps[1], 'down')).toBe(true);
    expect(shelves(apps, 'zzz')).toEqual([]);
  });
});

describe('footer of a tile', () => {
  it.each([
    [{}, { left: 'No questions', right: 'Set up' }],
    [{ folder: 'Folder with your films' }, { left: '1 question', right: 'Set up' }],
    [{ own: { name: 'jellyfin', port: 8096 } }, { left: 'You already have it', right: 'port 8096' }],
    [{ installed: { port: 8097, running: true }, own: { port: 1 } }, { left: 'Installed', right: 'port 8097', tone: 'ok' }],
    [{ installed: { running: false } }, { left: 'Installed, stopped', right: '', tone: 'muted' }],
    [{ job: { state: 'downloading', done: 105e6, total: 420e6 } }, { left: 'Installing 25%', right: '' }],
    [{ job: { state: 'starting', done: 1, total: 1 } }, { left: 'Installing', right: '' }],
    [{ job: { state: 'removing' } }, { left: 'Removing', right: '' }],
    [{ job: { state: 'failed' } }, { left: 'Not installed', right: '', tone: 'bad' }],
  ])('%j', (over, want) => expect(footer(app(over), true)).toEqual(want));
  it('offers no install without OrbStack', () => {
    expect(footer(app(), false).right).toBe('');
  });
});

describe('progress', () => {
  it('names the step', () => {
    expect(progress({ state: 'waiting' })).toEqual({ step: 0, percent: null, text: 'Waiting for the install before it' });
    expect(progress({ state: 'downloading', done: 105e6, total: 420e6 })).toEqual({ step: 0, percent: 25, text: 'Downloading, 105 of 420 MB' });
    expect(progress({ state: 'starting' })).toEqual({ step: 1, percent: null, text: 'Starting and waiting until it answers' });
    expect(progress({ state: 'removing' }).text).toBe('Removing what this install made');
  });
});

describe('notes', () => {
  const same = (s) => notes(app(), s, { name: s.name, port: String(s.port) });
  it('say why a value is not the usual one', () => {
    expect(same({ name: 'jellyfin', port: 8096 })).toEqual([]);
    expect(same({ name: 'jellyfin-2', port: 8097, portUsedBy: 'jellyfin', nameUsedBy: 'app' })).toEqual([
      'The usual port is already used by jellyfin, so this one gets 8097. Nothing changes for jellyfin.',
    ]);
    expect(same({ name: 'jellyfin-2', port: 8096, nameUsedBy: 'data' })).toEqual([
      'Data of an earlier Jellyfin is still on this Mac. This one starts empty, under the name jellyfin-2. The old data stays.',
    ]);
    expect(notes(app(), { name: 'a-2', port: 81, portUsedBy: 'x', nameUsedBy: 'data' }, { name: 'b', port: '82' })).toEqual([]);
  });
});

it('formValues sends the port as a number and refuses what is not one', () => {
  expect(formValues({ name: ' films ', port: ' 8097 ', folder: '/x' })).toEqual({ values: { name: 'films', port: 8097, folder: '/x' } });
  for (const port of ['', '80a', '8.5']) expect(formValues({ name: 'a', port }).error.field).toBe('port');
});

it('address keeps the name that the user came with', () => {
  expect(address('mac.local', 8096)).toBe('http://mac.local:8096');
});

it('finishedApps tells only what ended well since the last look', () => {
  const t = (id, state, kind = 'app') => ({ id, state, kind, action: 'install', name: `n${id}` });
  const before = [t(1, 'running'), t(2, 'running'), t(3, 'done'), t(4, 'running', 'program')];
  expect(finishedApps(before, [t(1, 'done'), t(2, 'failed'), t(3, 'done'), t(4, 'done', 'program'), t(5, 'done')])).toEqual(['n1']);
});

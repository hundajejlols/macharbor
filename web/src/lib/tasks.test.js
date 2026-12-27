import { describe, expect, it } from 'vitest';
import { mergeTasks, openAtFirst, taskDuration, taskFacts, taskStart, taskStatus, taskTitle } from './tasks.js';

const task = (over) => ({ id: 1, action: 'stop', kind: 'container', name: 'web', user: 'owner', state: 'done', start: '2026-01-02T03:04:05Z', end: '2026-01-02T03:04:09Z', ...over });

describe('mergeTasks', () => {
  it('puts the newest first and replaces tasks that changed', () => {
    let list = mergeTasks([], { reset: true, tasks: [task({ id: 1, state: 'running' }), task({ id: 2 })] });
    list = mergeTasks(list, { reset: false, tasks: [task({ id: 1 }), task({ id: 3 })] });
    expect(list.map((t) => `${t.id} ${t.state}`)).toEqual(['3 done', '2 done', '1 done']);
  });
  it('starts again after a reset', () => {
    expect(mergeTasks([task({ id: 9 })], { reset: true, tasks: [task({ id: 1 })] }).map((t) => t.id)).toEqual([1]);
    expect(mergeTasks([task({ id: 9 })], { reset: true, tasks: [] })).toEqual([]);
  });
  it('keeps the newest 500', () => {
    const many = Array.from({ length: 502 }, (_, i) => task({ id: i + 1 }));
    const list = mergeTasks([], { reset: false, tasks: many });
    expect([list.length, list[0].id, list.at(-1).id]).toEqual([500, 502, 3]);
  });
});

describe('taskTitle', () => {
  it.each([
    [{ action: 'start', kind: 'vm', name: 'debian' }, 'Start VM debian'],
    [{ action: 'install', kind: 'app', name: 'Jellyfin' }, 'Install Jellyfin'],
    [{ action: 'stop' }, 'Stop container web'],
    [{ action: 'restart', kind: 'compose', name: 'media' }, 'Restart project media'],
    [{ action: 'delete', kind: 'machine', name: 'dev' }, 'Delete machine dev'],
    [{ action: 'create' }, 'Create container web'],
    [{ action: 'backup' }, 'Back up container web'],
    [{ action: 'copy' }, 'Restore container web as a copy'],
    [{ action: 'replace' }, 'Restore container web in place'],
    [{ action: 'delete', kind: 'backup', name: 'web-1' }, 'Delete backup web-1'],
    [{ action: 'update', kind: 'panel', name: 'v1.2.3' }, 'Update MacHarbor to v1.2.3'],
    [{ action: 'restart', kind: 'panel', name: 'v1.2.3' }, 'Restart MacHarbor into v1.2.3'],
    [{ action: 'install', kind: 'program', name: 'Homebrew' }, 'Install Homebrew'],
    [{ action: 'dance', kind: 'unicorn', name: 'x' }, 'dance unicorn x'],
  ])('%o', (over, want) => expect(taskTitle(task(over))).toBe(want));
});

describe('taskStatus', () => {
  it.each([
    [{ state: 'running' }, 'Running', 'running'],
    [{ state: 'running', percent: 0 }, 'Running, 0%', 'running'],
    [{ state: 'running', percent: 42 }, 'Running, 42%', 'running'],
    [{}, 'OK', 'ok'],
    [{ notes: ['x'] }, 'OK, with notes', 'warn'],
    [{ state: 'canceled' }, 'Canceled', 'muted'],
    [{ state: 'failed', error: 'no  space\nleft' }, 'Error: no space left', 'error'],
    [{ state: 'failed', error: 'exit status 125: no such image' }, 'Error: no such image', 'error'],
    [{ state: 'failed' }, 'Error', 'error'],
  ])('%o', (over, text, tone) => expect(taskStatus(task(over))).toEqual({ text, tone }));
});

describe('taskDuration', () => {
  const start = Date.parse('2026-01-02T03:04:05Z');
  it('counts from the start to the end, or to now', () => {
    expect(taskDuration(task(), 0)).toBe('4 s');
    expect(taskDuration(task({ end: '2026-01-02T03:04:05.300Z' }), 0)).toBe('< 1 s');
    expect(taskDuration(task({ state: 'running', end: undefined }), start + 125_000)).toBe('2 min 5 s');
    expect(taskDuration(task({ state: 'running', end: undefined }), start + 7_500_000)).toBe('2 h 5 min');
  });
  it('never goes below zero when the clocks differ', () => {
    expect(taskDuration(task({ state: 'running', end: undefined }), start - 60_000)).toBe('< 1 s');
  });
  it('is not known for an interrupted task', () => {
    expect(taskDuration(task({ state: 'failed', end: undefined }), start)).toBe('—');
  });
});

describe('taskStart', () => {
  const now = new Date(2026, 0, 2, 12).getTime();
  it('shows only the time today and the day before that', () => {
    const at = (d) => ({ start: d.toISOString() });
    expect(taskStart(at(new Date(2026, 0, 2, 3, 4, 5)), now)).toBe('03:04:05');
    expect(taskStart(at(new Date(2026, 0, 1, 3, 4, 5)), now)).toBe('Jan 1, 03:04');
    expect(taskStart(at(new Date(2025, 11, 31, 3, 4, 5)), now)).toBe('Dec 31, 03:04');
  });
});

it('taskFacts lists what a closed row leaves out', () => {
  expect(taskFacts(task({ user: '' }), 0).map(([k, v]) => [k, k === 'Start' || k === 'End' ? typeof v : v])).toEqual([
    ['Start', 'string'],
    ['End', 'string'],
    ['Duration', '4 s'],
    ['User', 'auto'],
  ]);
  expect(taskFacts(task({ state: 'running', end: undefined, step: 'login' }), 0).at(-1)).toEqual(['Step', 'Starting it to set the user and password…']);
  expect(taskFacts(task({ state: 'running', end: undefined }), 0).map(([k]) => k)).not.toContain('End');
});

it('taskFacts writes the steps of an update as a word', () => {
  expect(taskFacts(task({ state: 'running', end: undefined, step: 'downloading' }), 0).at(-1)).toEqual(['Step', 'Downloading']);
});

it('openAtFirst follows the choice, else the size of the window', () => {
  expect(openAtFirst(null, false)).toBe(true);
  expect(openAtFirst(null, true)).toBe(false);
  expect(openAtFirst('open', true)).toBe(true);
  expect(openAtFirst('closed', false)).toBe(false);
});

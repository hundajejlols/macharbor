import { describe, expect, it } from 'vitest';
import { autoSummary, backupTarget, canBackUp, defaultInclude, exists, finishedNotice, jobPercent, jobTitle, planBytes, TRIGGER_LABEL } from './backups.js';

describe('backupTarget', () => {
  it('is the object itself', () => {
    expect(backupTarget({ kind: 'container', name: 'n8n', composeProject: '' })).toEqual({ kind: 'container', name: 'n8n' });
    expect(backupTarget({ kind: 'machine', name: 'box' })).toEqual({ kind: 'machine', name: 'box' });
  });
  it('is the whole project for one of its containers', () =>
    expect(backupTarget({ kind: 'container', name: 'shop-web-1', composeProject: 'shop' })).toEqual({ kind: 'compose', name: 'shop' }));
});

describe('canBackUp', () => {
  it('covers containers and machines', () => {
    expect(canBackUp({ kind: 'container' })).toBe(true);
    expect(canBackUp({ kind: 'machine' })).toBe(true);
    expect(canBackUp({ kind: 'vm' })).toBe(false);
    expect(canBackUp(undefined)).toBe(false);
  });
});

describe('exists', () => {
  const list = [
    { kind: 'container', name: 'shop-web-1', composeProject: 'shop' },
    { kind: 'container', name: 'n8n', composeProject: '' },
  ];
  it('finds the object a backup was made of', () => {
    expect(exists({ kind: 'container', name: 'n8n' }, list)).toBe(true);
    expect(exists({ kind: 'compose', name: 'shop' }, list)).toBe(true);
  });
  it('does not mix up kinds', () => {
    expect(exists({ kind: 'machine', name: 'n8n' }, list)).toBe(false);
    expect(exists({ kind: 'container', name: 'shop-web-1' }, list)).toBe(false);
  });
});

describe('plan', () => {
  const plan = {
    appBytes: 10,
    folders: [
      { path: '/a', bytes: 5, known: true, selected: true, reason: '' },
      { path: '/movies', bytes: 100, known: true, selected: false, reason: '' },
      { path: '/slow', bytes: 1, known: false, selected: false, reason: '' },
    ],
  };
  it('starts with what the server ticked', () => expect(defaultInclude(plan)).toEqual(['/a']));
  it('adds up the ticked folders', () => {
    expect(planBytes(plan, ['/a'])).toEqual({ bytes: 15, atLeast: false });
    expect(planBytes(plan, ['/a', '/slow'])).toEqual({ bytes: 16, atLeast: true });
  });
});

describe('job', () => {
  it('has a percentage only when the size is known', () => {
    expect(jobPercent({ done: 5, total: 10 })).toBe(50);
    expect(jobPercent({ done: 11, total: 10 })).toBe(100); // the size was an estimate
    expect(jobPercent({ done: 5, total: 0 })).toBeNull();
  });
  it('is named after what it does', () => {
    expect(jobTitle({ action: 'backup', name: 'n8n' })).toBe('Backing up “n8n”');
    expect(jobTitle({ action: 'copy', name: 'n8n' })).toBe('Restoring “n8n” as a copy');
    expect(jobTitle({ action: 'replace', name: 'n8n' })).toBe('Restoring “n8n”');
  });
});

describe('finishedNotice', () => {
  const run = { seq: 1, state: 'running', action: 'backup', name: 'n8n', notes: [] };
  it('says nothing while the job runs or when nobody saw it running', () => {
    expect(finishedNotice(run, run)).toBeNull();
    expect(finishedNotice(null, { ...run, state: 'done' })).toBeNull();
    expect(finishedNotice({ ...run, state: 'done' }, { ...run, state: 'done' })).toBeNull();
  });
  it('tells how it ended', () => {
    expect(finishedNotice(run, { ...run, state: 'done' })).toEqual({ kind: 'success', text: 'Backed up “n8n”' });
    expect(finishedNotice({ ...run, action: 'copy' }, { ...run, action: 'copy', state: 'done', result: 'n8n-copy' })).toEqual({
      kind: 'success',
      text: 'Restored “n8n” as “n8n-copy”',
    });
    expect(finishedNotice(run, { ...run, state: 'failed', error: 'The disk is full.' })).toEqual({
      kind: 'error',
      text: 'Could not back up “n8n”: The disk is full.',
    });
    expect(finishedNotice(run, { ...run, state: 'canceled' })).toEqual({ kind: 'info', text: 'Canceled the backup of “n8n”' });
  });
  it('notices a job that started and ended between two looks', () =>
    expect(finishedNotice(run, { ...run, seq: 2, name: 'other', state: 'done' }).text).toBe('Backed up “other”'));
});

describe('autoSummary', () => {
  const at = '2026-01-02T03:00:00Z';
  it('tells how the last daily run went', () => {
    expect(autoSummary({ running: false, last: null })).toBe('');
    expect(autoSummary({ running: true, last: { started: at, finished: null, done: 1, problems: [] } })).toBe('Running now');
    expect(autoSummary({ running: false, last: { finished: at, done: 3, problems: [], canceled: false } })).toBe('3 backed up');
    expect(autoSummary({ running: false, last: { finished: at, done: 0, problems: [], canceled: false } })).toBe('nothing was running');
    expect(autoSummary({ running: false, last: { finished: at, done: 1, problems: [{}], canceled: false } })).toBe('1 backed up, 1 problem');
    expect(autoSummary({ running: false, last: { finished: at, done: 0, problems: [{}, {}], canceled: false } })).toBe('0 backed up, 2 problems');
    expect(autoSummary({ running: false, last: { finished: at, done: 1, problems: [], canceled: true } })).toBe('canceled after 1 backup');
    expect(autoSummary({ running: false, last: { finished: null, done: 0, problems: [], canceled: false } })).toBe('interrupted, because MacHarbor was stopped');
  });
});

describe('TRIGGER_LABEL', () => {
  it('marks what the user did not make by hand', () =>
    expect(TRIGGER_LABEL).toEqual({ auto: 'automatic', 'before-restore': 'made before a restore' }));
});

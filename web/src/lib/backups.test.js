import { describe, expect, it } from 'vitest';
import { BACKUP_KIND, isVM, autoSummary, backupTarget, canBackUp, defaultInclude, exists, finishedNotice, jobPercent, jobTitle, planBytes, TRIGGER_LABEL, appHistory } from './backups.js';

describe('backupTarget', () => {
  it('is the object itself', () => {
    expect(backupTarget({ kind: 'container', name: 'n8n', composeProject: '' })).toEqual({ kind: 'container', name: 'n8n' });
    expect(backupTarget({ kind: 'machine', name: 'box' })).toEqual({ kind: 'machine', name: 'box' });
  });
  it('is a VM of its engine', () =>
    expect(backupTarget({ kind: 'vm', engine: 'qemu', name: 'x' })).toEqual({ kind: 'qemu', name: 'x' }));
  it('is the whole project for one of its containers', () =>
    expect(backupTarget({ kind: 'container', name: 'shop-web-1', composeProject: 'shop' })).toEqual({ kind: 'compose', name: 'shop' }));
});

describe('canBackUp', () => {
  it('covers containers, machines and VMs', () => {
    expect(canBackUp({ kind: 'container' })).toBe(true);
    expect(canBackUp({ kind: 'machine' })).toBe(true);
    expect(canBackUp({ kind: 'vm' })).toBe(true);
    expect(canBackUp(undefined)).toBe(false);
  });
});

describe('kinds of VMs', () => {
  it('have names', () => expect([BACKUP_KIND.tart, BACKUP_KIND.qemu]).toEqual(['Tart VM', 'QEMU VM']));
  it('are told from the rest', () => expect(['tart', 'qemu', 'machine', 'container', undefined].map(isVM)).toEqual([true, true, false, false, false]));
  it('stay apart when the names are the same', () => {
    const vms = [{ kind: 'vm', engine: 'tart', name: 'x' }];
    expect(exists({ kind: 'tart', name: 'x' }, vms)).toBe(true);
    expect(exists({ kind: 'qemu', name: 'x' }, vms)).toBe(false);
    const list = { backups: [{ kind: 'tart', name: 'x', created: '2026-01-01' }, { kind: 'qemu', name: 'x', created: '2026-01-02' }], auto: {} };
    expect(appHistory(list, backupTarget(vms[0])).map((e) => e.backup.kind)).toEqual(['tart']);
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

describe('appHistory', () => {
  const b = (id, name, created, kind = 'compose') => ({ id, name, kind, created, bytes: 1 });
  const list = (problems, backups = [], started = '2026-12-25T03:00:00Z') => ({ backups, auto: { last: { started, problems } } });
  const missed = { kind: 'compose', name: 'photos', error: 'No space.', outcome: 'missed' };

  it('has the backups of one app, newest first', () => {
    const all = [b('1', 'photos', '2026-12-23T03:00:00Z'), b('2', 'notes', '2026-12-24T03:00:00Z'), b('3', 'photos', '2026-12-24T03:00:00Z'), b('4', 'photos', '2026-12-24T04:00:00Z', 'container')];
    expect(appHistory(list([], all), { kind: 'compose', name: 'photos' }).map((e) => e.backup.id)).toEqual(['3', '1']);
  });
  it('puts a backup that failed in the last daily run in its place', () => {
    const all = [b('1', 'photos', '2026-12-24T03:00:00Z'), b('2', 'photos', '2026-12-25T09:00:00Z')];
    expect(appHistory(list([missed], all), { kind: 'compose', name: 'photos' })).toEqual([
      { when: '2026-12-25T09:00:00Z', backup: all[1] },
      { when: '2026-12-25T03:00:00Z', label: 'Failed', error: 'No space.' },
      { when: '2026-12-24T03:00:00Z', backup: all[0] },
    ]);
  });
  it('does not call a run of 0.3.0 failed, and leaves out what was backed up', () => {
    const of = (outcome) => appHistory(list([{ ...missed, outcome }]), { kind: 'compose', name: 'photos' }).map((e) => e.label);
    expect(of(undefined)).toEqual(['Problem']);
    expect(of('backedUp')).toEqual([]);
  });
  it('is empty while nothing is known', () => {
    expect(appHistory(null, { kind: 'compose', name: 'x' })).toEqual([]);
    expect(appHistory({ backups: [], auto: { last: null } }, { kind: 'compose', name: 'x' })).toEqual([]);
  });
});

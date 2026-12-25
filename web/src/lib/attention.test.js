import { describe, expect, it } from 'vitest';
import { backupAttention, missedBackups } from './attention.js';

const now = new Date(2026, 11, 25, 9, 0);
const night = new Date(2026, 11, 25, 3, 0).toISOString();
const missed = (name, kind = 'container') => ({ kind, name, error: 'No space.', outcome: 'missed' });
const list = (problems, more = {}, backups = []) => ({ backups, auto: { enabled: true, running: false, problem: '', last: { started: night, finished: night, problems, ...more } } });

describe('backupAttention', () => {
  it('names the app and the reason', () => {
    expect(backupAttention(list([missed('photos')]), now)).toEqual({ title: 'photos was not backed up last night.', text: 'No space.' });
  });
  it('counts several', () => {
    expect(backupAttention(list([missed('a'), missed('b')]), now)).toEqual({ title: '2 apps were not backed up last night.', text: '' });
  });
  it('says the date when it was not last night', () => {
    const started = new Date(2026, 11, 23, 14, 5).toISOString();
    expect(backupAttention(list([missed('a')], { started }), now).title).toBe('a was not backed up on 23 Dec, 14:05.');
    expect(backupAttention(list([missed('a')], { started: new Date(2026, 11, 24, 3).toISOString() }), now).title).toMatch(/on 24 Dec, 03:00/);
  });
  it('never calls a good backup missing', () => {
    expect(backupAttention(list([{ ...missed('a'), outcome: 'backedUp' }]), now)).toBe(null);
  });
  it('does not guess about runs saved by 0.3.0', () => {
    const old = { name: 'a', error: 'Something.' };
    expect(backupAttention(list([old]), now)).toEqual({ title: 'The last automatic backup reported a problem with a.', text: 'Something.' });
    expect(missedBackups(list([old]))).toEqual([]);
  });
  it('is quiet once the app was backed up again', () => {
    const later = { kind: 'container', name: 'a', created: new Date(2026, 11, 25, 8).toISOString() };
    expect(backupAttention(list([missed('a')], {}, [later]), now)).toBe(null);
    expect(backupAttention(list([missed('a', 'compose')], {}, [later]), now)).not.toBe(null);
    expect(backupAttention(list([missed('a')], {}, [{ ...later, created: new Date(2026, 11, 24).toISOString() }]), now)).not.toBe(null);
  });
  it('says that a due run waits', () => {
    const l = list([]);
    l.auto.problem = 'The backup folder is not available.';
    expect(backupAttention(l, now)).toEqual({ title: 'The automatic backup is waiting.', text: 'The backup folder is not available.' });
  });
  it('is quiet when there is nothing to say', () => {
    expect(backupAttention(null, now)).toBe(null);
    expect(backupAttention({ backups: [], auto: { enabled: true, last: null } }, now)).toBe(null);
    const off = list([missed('a')]);
    off.auto.enabled = false;
    expect(backupAttention(off, now)).toBe(null);
    const running = list([missed('a')]);
    running.auto.running = true;
    expect(backupAttention(running, now)).toBe(null);
  });
});

import { describe, expect, it } from 'vitest';
import { ABOUT, again, askable, blocked, express, expressText, how, lost, moving, progress, status, steps, summaryText, undoable, warning, wasBefore } from './server.js';

const view = (states = {}, more = {}) => ({
  items: Object.keys(ABOUT).map((id) => ({ id, state: states[id] || 'off' })),
  fileVault: false, macBook: false, password: false, command: '', ...more,
});
const item = (v, id) => v.items.find((x) => x.id === id);

describe('Express', () => {
  it('takes everything that is possible and not set', () => {
    expect(express(view())).toHaveLength(9);
    expect(express(view({ sleep: 'set', ssh: 'done', plug: 'unavailable' }))).toEqual(['power', 'saver', 'updates', 'share', 'auto', 'apps']);
  });
  it('never touches an encrypted disk, but Advanced asks', () => {
    const v = view({}, { fileVault: true });
    expect(express(v)).not.toContain('auto');
    expect(askable(v).map((x) => x.id)).toContain('auto');
    expect(how(item(v, 'auto'), v).text).toBe('stays off');
    expect(steps(item(v, 'auto'), v)).toHaveLength(5);
    expect(blocked(item(v, 'ssh'), v)).toBe(false);
  });
  it('does not ask about what is on its way', () => {
    expect(askable(view({ share: 'needs', auto: 'waiting', ssh: 'failed' })).map((x) => x.id)).toEqual(['sleep', 'power', 'plug', 'saver', 'updates', 'ssh', 'apps']);
  });
  it('warns before the change', () => {
    expect(warning(['ssh', 'auto'])).toMatch(/password must be strong.*whoever has the Mac/);
    expect(warning(['share'])).not.toMatch(/whoever/);
    expect(warning(['sleep'])).toBe('');
  });
  it('says what the user has to do', () => {
    expect(expressText(express(view()))).toBe('One click here, one password on the Mac, then two switches only you can turn on.');
    expect(expressText(['saver'])).toBe('One click here.');
    expect(expressText(['share'])).toBe('One click here, then one switch only you can turn on.');
    expect(expressText([])).toBe('Nothing to do here.');
    expect(summaryText(['ssh', 'share', 'auto'])).toBe('macOS will ask for your password once, on the Mac’s screen. Then 2 steps are yours.');
    expect(summaryText([])).toBe('You answered no to everything.');
  });
});

it('describes the rows', () => {
  const v = view({ sleep: 'done', power: 'set', ssh: 'failed', updates: 'failed', share: 'needs', auto: 'waiting', saver: 'skipped' });
  expect(progress(v)).toBe('2 done, 1 to go, 1 needs you, 2 failed.');
  expect(moving(v)).toBe(true);
  expect(moving(view({ ssh: 'failed' }))).toBe(false);
  expect(status({ id: 'ssh', state: 'failed', why: 'No.' }, v)).toEqual({ icon: 'close', text: 'Failed', detail: 'No.' });
  expect(status(item(v, 'saver'), v).text).toBe('Left as it is');
  expect(again('ssh', v)).toEqual(['updates', 'ssh']); // one password window
  expect(again('apps', v)).toEqual(['apps']);
});

describe('Undo', () => {
  const v = {
    items: [
      { id: 'sleep', state: 'set', before: '10' },
      { id: 'power', state: 'set' },
      { id: 'saver', state: 'done', before: '' },
      { id: 'updates', state: 'failed', undo: true, before: 'x' },
      { id: 'ssh', state: 'failed' },
      { id: 'share', state: 'needs', undo: true, before: 'off' },
      { id: 'apps', state: 'off', reset: true, before: 'off' },
    ],
  };
  it('offers only what MacHarbor has changed', () => {
    expect(undoable(v).map((it) => it.id)).toEqual(['sleep', 'saver', 'updates']);
    expect(lost(v).map((it) => it.id)).toEqual(['apps']);
    expect(v.items.filter((it) => it.before !== undefined).map(wasBefore)).toEqual(['slept after 10 min', 'as macOS decides', 'your earlier choice', 'off', 'off']);
    expect(wasBefore({ id: 'plug', before: 'failure' })).toBe('only after a power failure');
    expect(wasBefore({ id: 'saver', before: '1200' })).toBe('started after 20 min');
  });
  it('knows that a setting is on until its undo has worked', () => {
    expect(askable(v).map((it) => it.id)).toEqual(['ssh', 'apps']);
    expect(how(v.items[3], v).text).toBe('already set');
    expect(how(v.items[5], v).text).toBe('already set');
    expect(how(v.items[4], v).text).toBe('Mac password');
  });
  it('does not offer automatic login again on an encrypted disk', () => {
    const auto = { items: [{ id: 'auto', state: 'off', reset: true, before: 'off' }], fileVault: false };
    expect(lost(auto)).toHaveLength(1);
    expect(lost({ ...auto, fileVault: true })).toHaveLength(0);
  });
  it('does not mix both directions', () => {
    expect(again('ssh', v)).toEqual(['ssh']);
    expect(again('updates', v)).toEqual(['updates']);
    expect(steps(v.items[5], v)[1]).toBe('Switch off Screen Sharing.');
    expect(status({ id: 'ssh', state: 'applying', undo: true }, v).text).toBe('Putting back');
    expect(askable({ items: [{ id: 'ssh', state: 'undone' }] })).toHaveLength(1);
  });
});

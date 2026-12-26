import { expect, it } from 'vitest';
import { readPref, writePref } from './prefs.js';

const box = (data = {}) => ({ getItem: (k) => data[k] ?? null, setItem: (k, v) => (data[k] = v), removeItem: (k) => delete data[k], data });

it('keeps a choice in the browser', () => {
  const b = box();
  writePref('mh_range', 'week', b);
  expect(readPref('mh_range', ['hour', 'week'], 'hour', b)).toBe('week');
});

it('ignores a value that it does not know', () => {
  expect(readPref('mh_range', ['hour', 'week'], 'hour', box({ mh_range: 'century' }))).toBe('hour');
});

it('null forgets the choice', () => {
  const b = box({ mh_theme: 'dark' });
  writePref('mh_theme', null, b);
  expect(b.data).toEqual({});
});

it('works without storage', () => {
  const blocked = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); } };
  expect(readPref('mh_theme', ['dark'], 'system', blocked)).toBe('system');
  expect(() => writePref('mh_theme', 'dark', blocked)).not.toThrow();
});

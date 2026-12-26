import { expect, it } from 'vitest';
import { idleOptions, passwordError, sectionOf, SECTIONS } from './settings.js';

it('sectionOf knows the sections only', () => {
  expect(sectionOf('account').id).toBe('account');
  expect(sectionOf('nope')).toBe(undefined);
  expect(sectionOf('')).toBe(SECTIONS[0]);
});

it('passwordError names the field', () => {
  const ok = { current: 'old', password: 'long-enough-1', repeat: 'long-enough-1' };
  expect(passwordError(ok)).toBe(null);
  expect(passwordError({ ...ok, current: '' }).field).toBe('current');
  expect(passwordError({ ...ok, password: 'short' }).field).toBe('password');
  expect(passwordError({ ...ok, repeat: 'other' })).toEqual({ field: 'repeat', text: 'The two new passwords are not the same.' });
});

it('idleOptions shows a value that the flag sets', () => {
  expect(idleOptions(15).map((o) => o.label)).toEqual(['5 minutes', '15 minutes', '1 hour']);
  expect(idleOptions(0.5).at(-1)).toEqual({ value: 0.5, label: '30 seconds' });
  expect(idleOptions(120).at(-1)).toEqual({ value: 120, label: '120 minutes' });
});

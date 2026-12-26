import { expect, it } from 'vitest';
import { idleOptions, newAddress, passwordError, portError, releaseURL, sectionOf, SECTIONS } from './settings.js';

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

it('portError wants a number that a panel can use', () => {
  expect(portError('9443')).toBe('');
  for (const bad of ['', 'abc', '80', '70000', '84.5']) expect(portError(bad)).toMatch(/1024 to 65535/);
});

it('newAddress keeps the host that the browser uses', () => {
  expect(newAddress({ hostname: 'Mac.local' }, 9443)).toBe('https://Mac.local:9443');
  expect(newAddress({ hostname: '[::1]' }, 9443)).toBe('https://[::1]:9443');
});

it('releaseURL names a release, else all of them', () => {
  expect(releaseURL('v0.7.1')).toMatch(/releases\/tag\/v0\.7\.1$/);
  expect(releaseURL('v0.7.1-2-gabc1234')).toMatch(/releases$/);
});

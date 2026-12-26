import { expect, it } from 'vitest';
import { itemStatus, phase, restartURL, summary, tokenFromHash } from './restart.js';

it('keeps the token in the address', () => {
  expect(tokenFromHash(new URL(restartURL('ABC'), 'https://Mac.local').hash)).toBe('ABC');
  expect(tokenFromHash('')).toBe('');
});

it('knows where the restart is', () => {
  const asked = { state: 'asked' };
  expect(phase({ view: asked, waited: 5 })).toBe('going');
  expect(phase({ view: asked, waited: 30 })).toBe('going');
  expect(phase({ view: asked, waited: 50 })).toBe('stuck'); // an open app asks something
  expect(phase({ view: asked, down: true, waited: 100 })).toBe('down');
  expect(phase({ view: asked, down: true, waited: 500 })).toBe('long');
  expect(phase({ view: null, down: true, waited: 5 })).toBe('down');
  expect(phase({ view: { state: 'back' }, waited: 500 })).toBe('back');
  expect(phase({ view: { ...asked, error: 'No.' }, waited: 5 })).toBe('error');
  expect(phase({ view: asked, missing: true, waited: 5 })).toBe('missing');
});

it('tells what came back', () => {
  const items = [{ state: 'running' }, { state: 'off' }];
  expect(summary({ items, done: false })).toMatch(/needs a moment/);
  expect(summary({ items, done: true, seconds: 95 })).toBe('Everything that is turned on came back, about 2 minutes after the click.');
  expect(summary({ items, done: true, seconds: 40 })).toMatch(/40 seconds/);
  expect(summary({ items: [...items, { state: 'failed' }], done: true })).toBe('One thing did not come back.');
  expect(itemStatus({ state: 'starting', why: 'Open it.' }).detail).toBeUndefined();
  expect(itemStatus({ state: 'failed', why: 'Open it.' })).toEqual({ icon: 'close', text: 'Not running', detail: 'Open it.' });
});

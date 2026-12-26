import { describe, expect, it } from 'vitest';
import { accountError, codeFromHash, engineView, panelURLs, passwordStrength, waitForPanel } from './setup.js';

describe('codeFromHash', () => {
  it('takes the code from the link', () => {
    expect(codeFromHash('#k7f3-a2b4-xw5p-h2tn')).toBe('k7f3-a2b4-xw5p-h2tn');
    expect(codeFromHash('')).toBe('');
    expect(codeFromHash('#%E0%A4%A')).toBe('');
  });
});

describe('accountError', () => {
  const ok = { username: 'admin', password: 'correct-horse', repeat: 'correct-horse' };
  it('accepts a valid account', () => expect(accountError(ok)).toBe(''));
  it('needs a username', () => expect(accountError({ ...ok, username: '  ' })).toMatch(/username/));
  it('counts characters like the server, not UTF-16 units', () => {
    const five = '😀'.repeat(5);
    expect(accountError({ ...ok, password: five, repeat: five })).toMatch(/10 characters/);
  });
  it('limits the length in bytes', () => {
    const long = 'é'.repeat(37);
    expect(accountError({ ...ok, password: long, repeat: long })).toMatch(/too long/);
  });
  it('needs matching passwords', () => expect(accountError({ ...ok, repeat: 'x' })).toMatch(/do not match/));
});

describe('passwordStrength', () => {
  const level = (p) => passwordStrength(p).level;
  it('counts characters and kinds of characters', () => {
    expect(level('')).toBe(0);
    expect(level('Short-1')).toBe(1);
    expect(level('onlyletters')).toBe(2);
    expect(level('Letters-and-1')).toBe(3);
    expect(level('fourteenletter')).toBe(3);
    expect(level('😀'.repeat(5))).toBe(1); // as the server counts
  });
  it('says how much is missing', () => expect(passwordStrength('Short-1').text).toBe('Too short: 7 of 10 characters.'));
});

describe('engineView', () => {
  it('offers the download only when OrbStack is missing', () => {
    expect(engineView({ available: true })).toMatchObject({ ok: true, download: false });
    expect(engineView({ available: false, reason: 'OrbStack is not installed' })).toMatchObject({ ok: false, download: true });
    expect(engineView({ available: false, reason: 'OrbStack is not running' })).toMatchObject({ ok: false, download: false });
  });
});

describe('panelURLs', () => {
  const urls = [
    { url: 'https://localhost:8443', tailscale: false },
    { url: 'https://Mac.local:8443', tailscale: false },
    { url: 'https://100.64.0.9:8443', tailscale: true },
  ];
  it('lists Tailscale addresses only when allowed', () => {
    expect(panelURLs(urls, false).map((u) => u.url)).toEqual([urls[0].url, urls[1].url]);
    expect(panelURLs(urls, true)).toHaveLength(3);
  });
  it('says where an address works', () => {
    expect(panelURLs(urls, true).map((u) => u.note)).toEqual(['only on the Mac itself', '', 'over Tailscale']);
  });
});

describe('waitForPanel', () => {
  const answers = (...statuses) => async () => {
    const status = statuses.length > 1 ? statuses.shift() : statuses[0];
    if (status !== 200) throw Object.assign(new Error('x'), { status });
  };
  const sleep = async () => {};
  it('waits through the setup, the restart and the closed port', async () => {
    expect(await waitForPanel(answers(503, 0, 0, 409, 401), { sleep })).toBe(true);
  });
  it('waits for the next server when this one stops', async () => {
    expect(await waitForPanel(answers(200, 200, 0, 401), { sleep, fresh: true })).toBe(true);
    expect(await waitForPanel(answers(200), { sleep, fresh: true, tries: 3 })).toBe(false);
  });
  it('gives up', async () => {
    expect(await waitForPanel(answers(0), { sleep, tries: 3 })).toBe(false);
  });
});

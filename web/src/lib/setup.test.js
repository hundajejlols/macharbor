import { describe, expect, it } from 'vitest';
import { accountError, codeFromHash, defaultAccess, engineView, panelURLs, waitForPanel } from './setup.js';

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

describe('defaultAccess', () => {
  it('is the home network only', () => expect(defaultAccess({ viaTailscale: false, tailscaleFlag: null })).toBe(false));
  it('keeps Tailscale for someone who came over it', () =>
    expect(defaultAccess({ viaTailscale: true, tailscaleFlag: null })).toBe(true));
  it('follows the flag', () => {
    expect(defaultAccess({ viaTailscale: false, tailscaleFlag: true })).toBe(true);
    expect(defaultAccess({ viaTailscale: false, tailscaleFlag: false })).toBe(false);
  });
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
  it('gives up', async () => {
    expect(await waitForPanel(answers(0), { sleep, tries: 3 })).toBe(false);
  });
});

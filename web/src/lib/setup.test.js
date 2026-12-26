import { describe, expect, it } from 'vitest';
import { accountError, codeFromHash, keepCode, panelURLs, passwordStrength, waitForPanel } from './setup.js';

describe('codeFromHash', () => {
  it('takes the code from the link', () => {
    expect(codeFromHash('#k7f3-a2b4-xw5p-h2tn')).toBe('k7f3-a2b4-xw5p-h2tn');
    expect(codeFromHash('')).toBe('');
    expect(codeFromHash('#%E0%A4%A')).toBe('');
  });
});

describe('keepCode', () => {
  const box = () => {
    const m = new Map();
    return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) };
  };
  it('survives a reload until the account exists', () => {
    const tab = box();
    expect(keepCode('', tab)).toBe('');
    expect(keepCode('k7f3', tab)).toBe('k7f3');
    expect(keepCode('', tab)).toBe('k7f3');
    expect(keepCode('new', tab)).toBe('new'); // MacHarbor was started again
    keepCode(null, tab);
    expect(keepCode('', tab)).toBe('');
  });
  it('works without the storage', () => {
    const closed = { getItem() { throw new Error(); }, setItem() { throw new Error(); }, removeItem() { throw new Error(); } };
    expect(keepCode('k7f3', closed)).toBe('k7f3');
    expect(keepCode('', closed)).toBe('');
    keepCode(null, closed);
  });
});

describe('accountError', () => {
  const ok = { username: 'admin', password: 'correct-horse', repeat: 'correct-horse' };
  it('accepts a valid account', () => expect(accountError(ok)).toBeNull());
  it('needs a username', () => expect(accountError({ ...ok, username: '  ' })).toEqual({ field: 'user', text: 'Enter a username.' }));
  it('counts characters like the server, not UTF-16 units', () => {
    const five = '😀'.repeat(5);
    expect(accountError({ ...ok, password: five, repeat: five }).text).toMatch(/10 characters/);
  });
  it('limits the length in bytes', () => {
    const long = 'é'.repeat(37);
    expect(accountError({ ...ok, password: long, repeat: long }).text).toMatch(/too long/);
  });
  it('needs matching passwords', () => expect(accountError({ ...ok, repeat: 'x' })).toEqual({ field: 'repeat', text: 'The passwords do not match.' }));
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
  it('warns about passwords that everybody tries first', () => {
    for (const p of ['password12', 'P@ssw0rd123!', '1234567890', 'Qwertyuiop1', '2026Welcome!', 'macharbor-1', 'aaaaaaaaaaaaaaaa', 'abcabcabcabcabc']) {
      expect([p, level(p)]).toEqual([p, 1]);
    }
    for (const p of ['my-password-is-a-boat', 'administrating', 'пароль-и-лодка', '#8!94$%&19(']) expect([p, level(p) > 1]).toEqual([p, true]);
    expect(passwordStrength('password12').text).toBe('Easy to guess. Try a few words that do not belong together.');
  });
  it('says how much is missing', () => expect(passwordStrength('Short-1').text).toBe('Too short: 7 of 10 characters.'));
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

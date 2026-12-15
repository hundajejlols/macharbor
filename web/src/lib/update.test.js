import { describe, expect, it } from 'vitest';
import { badgeText, safeReleaseURL, REFRESH_MS } from './update.js';

describe('badgeText', () => {
  it('names the new version when one is available', () => {
    expect(badgeText({ enabled: true, available: true, latest: 'v0.1.5' })).toBe('⬆ 0.1.5 available');
  });

  it('is empty when there is nothing to show', () => {
    expect(badgeText({ enabled: true, available: false, latest: 'v0.1.5' })).toBe('');
    expect(badgeText({ enabled: false, available: true, latest: 'v0.1.5' })).toBe('');
    expect(badgeText({ enabled: true, available: true })).toBe('');
    expect(badgeText(null)).toBe('');
    expect(badgeText(undefined)).toBe('');
  });
});

describe('safeReleaseURL', () => {
  it('keeps a MacHarbor release page', () => {
    const u = 'https://github.com/hundajejlols/macharbor/releases/tag/v0.1.5';
    expect(safeReleaseURL(u)).toBe(u);
  });

  it('drops anything else', () => {
    expect(safeReleaseURL('javascript:alert(1)')).toBe('');
    expect(safeReleaseURL('https://github.com/someone/macharbor/releases/x')).toBe('');
    expect(safeReleaseURL('http://github.com/hundajejlols/macharbor/releases/x')).toBe('');
    expect(safeReleaseURL('https://github.com/hundajejlols/macharbor/releases.evil.example/x')).toBe('');
    expect(safeReleaseURL(undefined)).toBe('');
    expect(safeReleaseURL(42)).toBe('');
  });
});

describe('REFRESH_MS', () => {
  it('is one hour', () => {
    expect(REFRESH_MS).toBe(60 * 60 * 1000);
  });
});

import { describe, expect, it } from 'vitest';
import { NODE_TABS, barPercent, engineDown, engineName, overviewEmptyState, pickNodeTab } from './overview.js';

describe('overviewEmptyState', () => {
  const up = { engine: 'orbstack', available: true };
  const down = { engine: 'orbstack', available: false, reason: 'OrbStack is not running' };
  it('is null when there are workloads', () => {
    expect(overviewEmptyState([down], [{ id: 'x' }])).toBe(null);
  });
  it('is "engine-down" when every engine is unavailable', () => {
    expect(overviewEmptyState([down], [])).toBe('engine-down');
    expect(overviewEmptyState([down, { ...down, engine: 'other' }], [])).toBe('engine-down');
  });
  it('is "empty" when some engine works or none is reported', () => {
    expect(overviewEmptyState([up], [])).toBe('empty');
    expect(overviewEmptyState([up, { engine: 'tart', available: false, reason: 'Tart is not installed' }], [])).toBe('empty');
    expect(overviewEmptyState([down, { ...up, engine: 'other' }], [])).toBe('empty');
    expect(overviewEmptyState([], [])).toBe('empty');
  });
});

describe('barPercent', () => {
  it('passes values within 0–100', () => {
    expect(barPercent(0)).toBe(0);
    expect(barPercent(42.5)).toBe(42.5);
    expect(barPercent(100)).toBe(100);
  });
  it('clamps above 100 and below 0', () => {
    expect(barPercent(250)).toBe(100);
    expect(barPercent(-3)).toBe(0);
  });
  it('is 0 for missing values', () => {
    expect(barPercent(NaN)).toBe(0);
    expect(barPercent(undefined)).toBe(0);
    expect(barPercent(null)).toBe(0);
    expect(barPercent(Infinity)).toBe(0);
  });
});

describe('engineName', () => {
  it('names known engines and passes others through', () => {
    expect(engineName('orbstack')).toBe('OrbStack');
    expect(engineName('tart')).toBe('Tart');
    expect(engineName('other')).toBe('other');
  });
});

describe('engineDown', () => {
  it('says what to do when OrbStack is off, and the reason otherwise', () => {
    const off = engineDown([{ engine: 'orbstack', available: false, reason: 'OrbStack is not running' }], 'mini');
    expect(off.title).toBe('OrbStack is not running');
    expect(off.text).toContain('Open OrbStack on mini');
    const other = engineDown([{ engine: 'orbstack', available: false, reason: 'Could not fetch the list: boom' }]);
    expect(other.title).toBe('Could not fetch the list: boom');
    expect(other.text).not.toContain('Open OrbStack');
    expect(engineDown([{ engine: 'orbstack', available: false }]).title).toBe('OrbStack is unavailable');
  });
});

describe('pickNodeTab', () => {
  it('falls back to the overview', () => {
    expect(['backups', 'shell', '', 'nope'].map(pickNodeTab)).toEqual(['backups', 'shell', 'overview', 'overview']);
  });
});

describe('NODE_TABS', () => {
  it('lists the tabs', () => {
    expect(NODE_TABS).toEqual([
      { value: 'overview', label: 'Overview' },
      { value: 'backups', label: 'Backups' },
      { value: 'server', label: 'Server' },
      { value: 'programs', label: 'Programs' },
      { value: 'shell', label: 'Shell' },
    ]);
  });
});

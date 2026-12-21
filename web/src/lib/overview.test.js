import { describe, expect, it } from 'vitest';
import { NODE_TABS, barPercent, engineName, engineStatus, overviewEmptyState } from './overview.js';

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
    expect(engineName('other')).toBe('other');
  });
});

describe('engineStatus', () => {
  it('says "running" for an available engine', () => {
    expect(engineStatus({ engine: 'orbstack', available: true })).toBe('running');
  });
  it('gives the reason for an unavailable engine', () => {
    expect(engineStatus({ engine: 'orbstack', available: false, reason: 'OrbStack is not running' })).toBe('unavailable — OrbStack is not running');
    expect(engineStatus({ engine: 'orbstack', available: false })).toBe('unavailable');
  });
});

describe('NODE_TABS', () => {
  it('lists Summary, Backups and Shell', () => {
    expect(NODE_TABS).toEqual([
      { value: 'summary', label: 'Summary' },
      { value: 'backups', label: 'Backups' },
      { value: 'shell', label: 'Shell' },
    ]);
  });
});

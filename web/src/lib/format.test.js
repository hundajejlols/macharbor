import { describe, expect, it } from 'vitest';
import { byteUnit, formatBytes, formatPercent, formatPair, formatRunning, parsePorts, formatRate } from './format.js';

describe('formatBytes', () => {
  it('uses binary units and a dot as the decimal separator', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1536)).toBe('1.5 KB');
    expect(formatBytes(9.1 * 1024 ** 3)).toBe('9.1 GB');
    expect(formatBytes(90 * 1024 ** 2)).toBe('90 MB');
    expect(formatBytes(16 * 1024 ** 3)).toBe('16 GB');
    expect(formatBytes(1024 ** 4 * 2.25)).toBe('2.3 TB');
  });
  it('drops a trailing .0 and handles bad input', () => {
    expect(formatBytes(1024 ** 3)).toBe('1 GB');
    expect(formatBytes(undefined)).toBe('—');
    expect(formatBytes(-1)).toBe('—');
  });
});

describe('formatPair', () => {
  it('shares the unit of the total', () => {
    expect(formatPair(9.1 * 1024 ** 3, 16 * 1024 ** 3)).toBe('9.1 / 16 GB');
    expect(formatPair(512 * 1024 ** 2, 16 * 1024 ** 3)).toBe('0.5 / 16 GB');
  });
});

describe('formatPercent', () => {
  it('uses 0–1 decimals', () => {
    expect(formatPercent(0)).toBe('0%');
    expect(formatPercent(3.44)).toBe('3.4%');
    expect(formatPercent(12.4)).toBe('12%');
    expect(formatPercent(99.96)).toBe('100%');
    expect(formatPercent(NaN)).toBe('—');
  });
});

describe('formatRate', () => {
  it('shows bytes per second', () => {
    expect(formatRate(85 * 1024)).toBe('85 KB/s');
    expect(formatRate(0)).toBe('0 B/s');
  });
});

describe('parsePorts', () => {
  it('extracts published host ports once (IPv4 and IPv6)', () => {
    expect(parsePorts(['0.0.0.0:8096->8096/tcp', ':::8096->8096/tcp', '7359/udp'])).toEqual([
      { host: 8096, container: '8096/tcp', udp: false, label: '8096 → 8096/tcp' },
      { host: null, container: '7359/udp', udp: true, label: '7359/udp' },
    ]);
    expect(parsePorts(null)).toEqual([]);
  });
});

describe('byteUnit', () => {
  it('is the unit formatBytes uses for the value', () => {
    expect(byteUnit(512)).toEqual({ div: 1, name: 'B' });
    expect(byteUnit(1536)).toEqual({ div: 1024, name: 'KB' });
    expect(byteUnit(3 * 1024 ** 2)).toEqual({ div: 1024 ** 2, name: 'MB' });
    expect(byteUnit(NaN)).toEqual({ div: 1, name: 'B' });
  });
});

describe('formatRunning', () => {
  it('uses one plain unit', () => {
    expect(formatRunning(12 * 86400 + 5000)).toBe('12 days');
    expect(formatRunning(86400)).toBe('1 day');
    expect(formatRunning(7300)).toBe('2 hours');
    expect(formatRunning(61)).toBe('1 minute');
    expect(formatRunning(5)).toBe('less than a minute');
    expect(formatRunning(undefined)).toBe('');
  });
});

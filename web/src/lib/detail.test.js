import { describe, expect, it } from 'vitest';
import { detailTabs, hasStats, kindTitle, pickTab, workloadHeading, workloadSample } from './detail.js';

describe('detailTabs', () => {
  it('offers Summary, Console and Logs for containers', () => {
    expect(detailTabs({ kind: 'container' })).toEqual([
      { value: 'summary', label: 'Summary' },
      { value: 'console', label: 'Console' },
      { value: 'logs', label: 'Logs' },
    ]);
  });
  it('offers Summary and Console for machines', () => {
    expect(detailTabs({ kind: 'machine' })).toEqual([
      { value: 'summary', label: 'Summary' },
      { value: 'console', label: 'Console' },
    ]);
  });
  it('offers only Summary for unknown kinds', () => {
    expect(detailTabs({ kind: 'vm' })).toEqual([{ value: 'summary', label: 'Summary' }]);
    expect(detailTabs(undefined)).toEqual([{ value: 'summary', label: 'Summary' }]);
  });
});

describe('pickTab', () => {
  it('keeps a tab the workload has', () => {
    expect(pickTab('logs', { kind: 'container' })).toBe('logs');
    expect(pickTab('summary', { kind: 'machine' })).toBe('summary');
    expect(pickTab('console', { kind: 'machine' })).toBe('console');
  });
  it('falls back to Summary when the tab is not offered', () => {
    expect(pickTab('logs', { kind: 'machine' })).toBe('summary');
    expect(pickTab('nonsense', { kind: 'container' })).toBe('summary');
  });
});

describe('hasStats', () => {
  it('is true only for a running workload the server measured', () => {
    expect(hasStats({ state: 'running', hasStats: true, cpuPercent: 0, memBytes: 0 })).toBe(true);
    expect(hasStats({ state: 'running', hasStats: false, cpuPercent: 0, memBytes: 2048 })).toBe(false);
    expect(hasStats({ state: 'running', cpuPercent: 3, memBytes: 2048 })).toBe(false);
    expect(hasStats({ state: 'stopped', hasStats: true })).toBe(false);
    expect(hasStats(undefined)).toBe(false);
  });
});

describe('workloadSample', () => {
  it('gives cpu and mem of a running container with stats', () => {
    expect(workloadSample({ kind: 'container', state: 'running', hasStats: true, cpuPercent: 12.5, memBytes: 2048 })).toEqual({ cpu: 12.5, mem: 2048 });
    // measured zeros are values, not gaps
    expect(workloadSample({ kind: 'container', state: 'running', hasStats: true, cpuPercent: 0, memBytes: 0 })).toEqual({ cpu: 0, mem: 0 });
  });
  it('records a stopped container as zero, like the server', () => {
    expect(workloadSample({ kind: 'container', state: 'stopped', cpuPercent: 0, memBytes: 0 })).toEqual({ cpu: 0, mem: 0 });
  });
  it('has no samples for Linux machines, running or stopped', () => {
    expect(workloadSample({ kind: 'machine', state: 'running', hasStats: true, cpuPercent: 1, memBytes: 10 })).toBe(null);
    expect(workloadSample({ kind: 'machine', state: 'stopped' })).toBe(null);
  });
  it('is null when the stats are unknown (a gap, not a zero)', () => {
    // running container whose `docker stats` failed, even with a memory figure
    expect(workloadSample({ kind: 'container', state: 'running', hasStats: false, cpuPercent: 0, memBytes: 2048 })).toBe(null);
    // other states are not recorded
    expect(workloadSample({ kind: 'container', state: 'starting', hasStats: true, cpuPercent: 1, memBytes: 10 })).toBe(null);
    expect(workloadSample(undefined)).toBe(null);
  });
});

describe('kindTitle', () => {
  it('names the kind with a capital letter for the page header', () => {
    expect(kindTitle('container')).toBe('Container');
    expect(kindTitle('machine')).toBe('Linux machine');
  });
  it('falls back to Object', () => {
    expect(kindTitle('other')).toBe('Object');
    expect(kindTitle(undefined)).toBe('Object');
  });
});

describe('workloadHeading', () => {
  it('formats kind, vmid and name when vmid > 0', () => {
    expect(workloadHeading({ kind: 'container', vmid: 101, name: 'nginx' })).toBe('Container 101 (nginx)');
    expect(workloadHeading({ kind: 'machine', vmid: 102, name: 'ubuntu' })).toBe('Linux machine 102 (ubuntu)');
  });

  it('falls back to quoted name when vmid is 0 or omitted', () => {
    expect(workloadHeading({ kind: 'container', vmid: 0, name: 'nginx' })).toBe('Container “nginx”');
    expect(workloadHeading({ kind: 'container', name: 'nginx' })).toBe('Container “nginx”');
  });
});

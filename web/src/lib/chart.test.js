import { describe, expect, it } from 'vitest';
import { appendSample, axisTicks, chartPaths, formatValue, gapBuckets, lastValue, lineNames, niceMax, seriesFilled, seriesMax, seriesStroke, sumPoints, timeLabel } from './chart.js';

const GB = 1024 ** 3;
const KB = 1024;
const MB = 1024 ** 2;
const pt = (t, v, field = 'cpu') => ({ t, avg: v === null ? null : { [field]: v }, max: v === null ? null : { [field]: v * 2 } });

describe('chartPaths', () => {
  const opts = { width: 100, height: 50, max: 100, field: 'cpu', kind: 'avg' };

  it('returns no segments for an empty set or all gaps', () => {
    expect(chartPaths([], opts)).toEqual({ segments: [] });
    expect(chartPaths(undefined, opts)).toEqual({ segments: [] });
    expect(chartPaths([pt(0, null), pt(10, null)], opts)).toEqual({ segments: [] });
  });

  it('draws a single sample as one segment at the right edge', () => {
    const { segments } = chartPaths([pt(0, 50)], opts);
    expect(segments).toHaveLength(1);
    expect(segments[0].line).toBe('M100,25h0');
    expect(segments[0].area).toBe('M100,50L100,25L100,50Z');
  });

  it('scales values to the box (0 at the bottom, max at the top)', () => {
    const { segments } = chartPaths([pt(0, 0), pt(10, 50), pt(20, 100)], opts);
    expect(segments).toHaveLength(1);
    expect(segments[0].line).toBe('M0,50L50,25L100,0');
    expect(segments[0].area).toBe('M0,50L0,50L50,25L100,0L100,50Z');
  });

  it('starts a new segment after every gap instead of drawing to zero', () => {
    const pts = [pt(0, 10), pt(10, 20), pt(20, null), pt(30, 40), pt(40, null), pt(50, null), pt(60, 60)];
    const { segments } = chartPaths(pts, { ...opts, width: 60 });
    expect(segments.map((s) => s.line)).toEqual(['M0,45L10,40', 'M30,30h0', 'M60,20h0']);
  });

  it('treats a missing field or a non-number as a gap', () => {
    const pts = [pt(0, 10), { t: 10, avg: { other: 1 }, max: null }, pt(20, NaN), pt(30, 10)];
    expect(chartPaths(pts, { ...opts, width: 30 }).segments).toHaveLength(2);
  });

  it('clamps values to [0, max]', () => {
    const { segments } = chartPaths([pt(0, -5), pt(10, 250)], opts);
    expect(segments[0].line).toBe('M0,50L100,0');
  });

  it('reads the maximum series when kind is "max"', () => {
    const { segments } = chartPaths([pt(0, 10), pt(10, 25)], { ...opts, kind: 'max' });
    expect(segments[0].line).toBe('M0,40L100,25');
  });

  it('rounds coordinates to one decimal', () => {
    const { segments } = chartPaths([pt(0, 1), pt(10, 2), pt(20, 3)], { ...opts, width: 10, height: 30 });
    expect(segments[0].line).toBe('M0,29.7L5,29.4L10,29.1');
  });

  it('survives a zero or missing max', () => {
    const { segments } = chartPaths([pt(0, 0), pt(10, 0)], { ...opts, max: 0 });
    expect(segments[0].line).toBe('M0,50L100,50');
  });

  it('bridges a workload series (one sample per three buckets) into one line', () => {
    // 30 s samples in 10 s buckets: two empty buckets after every value,
    // one more here and there from timing jitter.
    const pts = [pt(0, 10), pt(10, null), pt(20, null), pt(30, 20), pt(40, null), pt(50, null), pt(60, null), pt(70, 30), pt(80, null), pt(90, null), pt(100, 40)];
    const { segments } = chartPaths(pts, { ...opts, maxGap: gapBuckets(30, 10) });
    expect(segments).toHaveLength(1);
    expect(segments[0].line).toBe('M0,45L30,40L70,35L100,30');
    expect(segments[0].area).toBe('M0,50L0,45L30,40L70,35L100,30L100,50Z');
    // without bridging, every value is a dot of its own
    expect(chartPaths(pts, opts).segments).toHaveLength(4);
  });

  it('still breaks the line at a gap longer than maxGap', () => {
    const pts = [pt(0, 10), pt(10, null), pt(20, null), pt(30, 20), pt(40, null), pt(50, null), pt(60, null), pt(70, null), pt(80, 30)];
    const { segments } = chartPaths(pts, { ...opts, width: 80, maxGap: 3 });
    expect(segments.map((s) => s.line)).toEqual(['M0,45L30,40', 'M80,35h0']);
  });

  it('never bridges to leading or trailing gaps', () => {
    const pts = [pt(0, null), pt(10, 10), pt(20, 20), pt(30, null)];
    const { segments } = chartPaths(pts, { ...opts, width: 30, maxGap: 3 });
    expect(segments.map((s) => s.line)).toEqual(['M10,45L20,40']);
  });
});

describe('gapBuckets', () => {
  it('bridges the buckets the cadence leaves empty, plus one for jitter', () => {
    expect(gapBuckets(10, 10)).toBe(1); // host, hour view
    expect(gapBuckets(30, 10)).toBe(3); // workloads, hour view
    expect(gapBuckets(10, 60)).toBe(1); // coarser ranges
    expect(gapBuckets(30, 60)).toBe(1);
    expect(gapBuckets(30, 86400)).toBe(1);
  });
  it('bridges nothing without a step (no data yet)', () => {
    expect(gapBuckets(30, undefined)).toBe(0);
  });
});

describe('series style', () => {
  it('draws a dashed series as an unfilled dashed line', () => {
    expect(seriesStroke({ dash: true })).toMatch(/^\d+ \d+$/);
    expect(seriesFilled({ dash: true, fill: true })).toBe(false);
  });
  it('draws other series solid, filled only when asked', () => {
    expect(seriesStroke({ fill: true })).toBe(null);
    expect(seriesFilled({ fill: true })).toBe(true);
    expect(seriesFilled({})).toBe(false);
  });
});

describe('axisTicks', () => {
  it('gives five percent labels from 0 to max', () => {
    expect(axisTicks(100, '%')).toEqual([
      { value: 0, label: '0%' },
      { value: 25, label: '25%' },
      { value: 50, label: '50%' },
      { value: 75, label: '75%' },
      { value: 100, label: '100%' },
    ]);
  });

  it('labels bytes in binary GB with a decimal dot', () => {
    expect(axisTicks(16 * GB, 'GB').map((t) => t.label)).toEqual(['0 GB', '4 GB', '8 GB', '12 GB', '16 GB']);
    expect(axisTicks(2 * GB, 'GB').map((t) => t.label)).toEqual(['0 GB', '0.5 GB', '1 GB', '1.5 GB', '2 GB']);
    expect(axisTicks(1.2 * GB, 'GB').map((t) => t.label)).toEqual(['0 GB', '0.3 GB', '0.6 GB', '0.9 GB', '1.2 GB']);
  });

  it('labels byte rates in the binary unit of the maximum', () => {
    expect(axisTicks(8 * MB, 'B/s').map((t) => t.label)).toEqual(['0 MB/s', '2 MB/s', '4 MB/s', '6 MB/s', '8 MB/s']);
    expect(axisTicks(1 * MB, 'B/s').map((t) => t.label)).toEqual(['0 MB/s', '0.25 MB/s', '0.5 MB/s', '0.75 MB/s', '1 MB/s']);
    expect(axisTicks(KB, 'B/s').map((t) => t.label)).toEqual(['0 KB/s', '0.25 KB/s', '0.5 KB/s', '0.75 KB/s', '1 KB/s']);
    expect(axisTicks(500 * KB, 'B/s').map((t) => t.label)).toEqual(['0 KB/s', '125 KB/s', '250 KB/s', '375 KB/s', '500 KB/s']);
  });

  it('rounds to at most two decimals', () => {
    expect(axisTicks(1, '%').map((t) => t.label)).toEqual(['0%', '0.25%', '0.5%', '0.75%', '1%']);
    expect(axisTicks(100 / 3, '%')[1].label).toBe('8.33%');
  });
});

describe('niceMax', () => {
  it('is always 100 for percent', () => {
    expect(niceMax(3, '%')).toBe(100);
    expect(niceMax(0, '%')).toBe(100);
  });
  it('rounds GB up to a value that splits into four round steps', () => {
    expect(niceMax(16 * GB, 'GB')).toBe(16 * GB);
    expect(niceMax(494.4 * GB, 'GB')).toBe(500 * GB);
    expect(niceMax(7 * GB, 'GB')).toBe(8 * GB);
    expect(niceMax(0.9 * GB, 'GB')).toBe(1 * GB);
  });
  it('rounds rates up in their binary unit and has a 1 KB/s floor for idle links', () => {
    expect(niceMax(7 * MB, 'B/s')).toBe(8 * MB);
    expect(niceMax(45 * MB, 'B/s')).toBe(50 * MB);
    expect(niceMax(300 * KB, 'B/s')).toBe(300 * KB);
    expect(niceMax(310 * KB, 'B/s')).toBe(400 * KB);
    expect(niceMax(1.5 * KB, 'B/s')).toBe(1.6 * KB);
    expect(niceMax(0, 'B/s')).toBe(KB);
    expect(niceMax(200, 'B/s')).toBe(KB);
    expect(niceMax(NaN, 'B/s')).toBe(KB);
  });
  it('moves to the next unit instead of a four-digit maximum', () => {
    expect(niceMax(1023 * KB, 'B/s')).toBe(MB);
    expect(axisTicks(niceMax(1023 * KB, 'B/s'), 'B/s').at(-1).label).toBe('1 MB/s');
  });
});

describe('formatValue', () => {
  it('formats a value in the chart unit', () => {
    expect(formatValue(12.34, '%')).toBe('12%');
    expect(formatValue(9.1 * GB, 'GB')).toBe('9.1 GB');
    expect(formatValue(1.5 * MB, 'B/s')).toBe('1.5 MB/s');
    expect(formatValue(300, 'B/s')).toBe('300 B/s');
    expect(formatValue(null, '%')).toBe('—');
  });
  it('never shows a small non-zero rate as zero', () => {
    expect(formatValue(0.2, 'B/s')).toBe('< 1 B/s');
    expect(formatValue(0.6, 'B/s')).toBe('1 B/s');
    expect(formatValue(0, 'B/s')).toBe('0 B/s');
  });
});

describe('lastValue', () => {
  it('returns the newest non-gap value', () => {
    const pts = [pt(0, 1), pt(10, 5), pt(20, null)];
    expect(lastValue(pts, 'cpu', 'avg')).toBe(5);
    expect(lastValue(pts, 'cpu', 'max')).toBe(10);
    expect(lastValue([pt(0, null)], 'cpu', 'avg')).toBeNull();
    expect(lastValue([], 'cpu', 'avg')).toBeNull();
  });
});

describe('seriesMax', () => {
  it('is the largest value of the given fields and kind, 0 when all gaps', () => {
    const pts = [
      { t: 0, avg: { rx: 5, tx: 9 }, max: { rx: 50, tx: 1 } },
      { t: 10, avg: null, max: null },
      { t: 20, avg: { rx: 7 }, max: { rx: 3 } },
    ];
    expect(seriesMax(pts, ['rx', 'tx'], 'avg')).toBe(9);
    expect(seriesMax(pts, ['rx', 'tx'], 'max')).toBe(50);
    expect(seriesMax(pts, ['rx'], 'avg')).toBe(7);
    expect(seriesMax([], ['rx'], 'avg')).toBe(0);
  });
});

describe('appendSample', () => {
  const pts = [pt(100, 1), pt(110, null), pt(120, 3)];

  it('adds a new bucket at the end and keeps the window length', () => {
    const out = appendSample(pts, 10, 134, { cpu: 7 });
    expect(out.map((p) => p.t)).toEqual([110, 120, 130]);
    expect(out[2]).toEqual({ t: 130, avg: { cpu: 7 }, max: { cpu: 7 } });
    expect(pts).toHaveLength(3); // not mutated
  });

  it('fills skipped buckets with gaps', () => {
    const out = appendSample(pts, 10, 150, { cpu: 7 });
    expect(out.map((p) => p.t)).toEqual([130, 140, 150]);
    expect(out[0].avg).toBeNull();
    expect(out[1].avg).toBeNull();
  });

  it('fills an empty current bucket', () => {
    const gap = [pt(100, 1), pt(110, null)];
    expect(appendSample(gap, 10, 115, { cpu: 4 })[1]).toEqual({ t: 110, avg: { cpu: 4 }, max: { cpu: 4 } });
  });

  it('never changes a bucket that already has data', () => {
    // from the server
    expect(appendSample(pts, 10, 125, { cpu: 9 })).toBe(pts);
    // from an earlier live sample
    const once = appendSample(pts, 10, 131, { cpu: 5 });
    const twice = appendSample(once, 10, 136, { cpu: 50 });
    expect(twice).toBe(once);
    expect(twice[2]).toEqual({ t: 130, avg: { cpu: 5 }, max: { cpu: 5 } });
  });

  it('ignores old samples, empty data and missing values', () => {
    expect(appendSample(pts, 10, 99, { cpu: 1 })).toBe(pts);
    expect(appendSample([], 10, 100, { cpu: 1 })).toEqual([]);
    expect(appendSample(pts, 10, 140, null)).toBe(pts);
  });

  it('jumps a whole window ahead to all gaps plus the sample', () => {
    const out = appendSample(pts, 10, 1000, { cpu: 2 });
    expect(out.map((p) => p.t)).toEqual([980, 990, 1000]);
    expect(out.slice(0, 2).every((p) => p.avg === null)).toBe(true);
  });
});

describe('timeLabel', () => {
  const t = Date.UTC(2026, 11, 12, 14, 5) / 1000;
  it('shows a clock time for hour and day, a date for longer ranges', () => {
    expect(timeLabel(t, 'hour')).toMatch(/^\d{2}:\d{2}$/);
    expect(timeLabel(t, 'day')).toMatch(/^\d{2}:\d{2}$/);
    expect(timeLabel(t, 'week')).toMatch(/^\d{1,2} Dec$/);
    expect(timeLabel(t, 'month')).toMatch(/^\d{1,2} Dec$/);
    expect(timeLabel(t, 'year')).toMatch(/^Dec 2026$/);
  });
});

describe('lineNames', () => {
  const box = { top: 6, bottom: 130 };
  const ys = (...lines) => lineNames(lines.map((y, i) => ({ text: 'n' + i, y })), box).map((n) => n.y);
  it('puts a name above its line, or below one at the top', () => {
    expect(ys(80)).toEqual([74]);
    expect(ys(6)).toEqual([20]);
  });
  it('keeps names apart', () => {
    for (const lines of [[80, 82], [6, 8], [129, 130], [6, 20], [130, 130]]) {
      const [a, b] = ys(...lines);
      expect(Math.abs(a - b)).toBeGreaterThanOrEqual(13);
      expect(Math.max(a, b)).toBeLessThanOrEqual(130);
    }
  });
  it('leaves lines without a name out', () => {
    expect(lineNames([{ text: '', y: 50 }], box)).toEqual([]);
  });
});

describe('sumPoints', () => {
  const r = (step, ...pts) => ({ step, points: pts.map(([t, cpu]) => ({ t, avg: cpu === null ? null : { cpu, mem: 10 }, max: cpu === null ? null : { cpu: 99, mem: 99 } })) });
  it('adds up the averages of the same moment', () => {
    expect(sumPoints([r(10, [0, 1], [10, 2]), r(10, [0, 3], [10, 4])])).toEqual({ step: 10, points: [{ t: 0, avg: { cpu: 4, mem: 20 }, max: null }, { t: 10, avg: { cpu: 6, mem: 20 }, max: null }] });
  });
  it('is a gap only where nothing is known', () => {
    expect(sumPoints([r(10, [0, null], [10, 2]), r(10, [0, null], [10, null])]).points.map((p) => p.avg?.cpu ?? null)).toEqual([null, 2]);
  });
  it('lines up answers that came one step apart', () => {
    expect(sumPoints([r(10, [0, 1], [10, 1]), r(10, [10, 5], [20, 5])]).points.map((p) => [p.t, p.avg.cpu])).toEqual([[10, 6], [20, 5]]);
  });
});

describe('niceMax of percent', () => {
  it('goes above 100 for work on several cores', () => {
    expect(niceMax(100, '%')).toBe(100);
    expect(niceMax(130, '%')).toBe(160);
  });
});

// Pure helpers for the metric charts (inline SVG, no chart library).
//
// Points come from GET /api/metrics: [{ t, avg: {field: n}|null, max: … }],
// oldest to newest, one per step. null (or a missing field) is a gap; a gap
// breaks the line, it is never drawn as a drop to zero.

import { byteUnit, formatBytes, formatRate } from './format.js';

const DASH = '—';
const GB = 1024 ** 3;
const KB = 1024;

export const RANGES = [
  { value: 'hour', label: 'Hour' },
  { value: 'day', label: 'Day' },
  { value: 'week', label: 'Week' },
  { value: 'month', label: 'Month' },
  { value: 'year', label: 'Year' },
];

export const KINDS = [
  { value: 'avg', label: 'Average' },
  { value: 'max', label: 'Maximum' },
];

const r1 = (v) => Math.round(v * 10) / 10;

function valueOf(p, field, kind) {
  const v = p?.[kind]?.[field];
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

// gapBuckets is how many empty buckets in a row chartPaths should bridge for
// a series sampled every cadence seconds shown in buckets of step seconds:
// the buckets a regular cadence leaves empty, plus one for timing jitter.
// Host (10 s) in the hour view (10 s buckets): 1; workloads (30 s): 3;
// any coarser range: 1.
export function gapBuckets(cadence, step) {
  if (!(cadence > 0) || !(step > 0)) return 0;
  return Math.max(0, Math.ceil(cadence / step) - 1) + 1;
}

// chartPaths maps the points onto a width × height box (y grows down) and
// returns one { line, area } SVG path pair per run of points without gaps.
// Up to maxGap empty buckets in a row are bridged (the line goes straight
// across them); a longer gap breaks the line. Values are clamped to
// [0, max]. A lone point is drawn as "h0", which a round line cap shows as
// a dot.
export function chartPaths(points, { width, height, max, field, kind = 'avg', maxGap = 0 }) {
  const segments = [];
  const n = points?.length || 0;
  const top = max > 0 ? max : 1;
  let run = [];
  let gap = 0;
  const flush = () => {
    if (!run.length) return;
    const pts = run.map(([x, y]) => `${x},${y}`).join('L');
    const x0 = run[0][0];
    const xn = run[run.length - 1][0];
    const line = `M${pts}` + (run.length === 1 ? 'h0' : '');
    const area = `M${x0},${height}L${pts}L${xn},${height}Z`;
    segments.push({ line, area });
    run = [];
  };
  for (let i = 0; i < n; i++) {
    const v = valueOf(points[i], field, kind);
    if (v === null) {
      gap++;
      continue;
    }
    if (gap > maxGap) flush();
    gap = 0;
    const c = Math.min(Math.max(v, 0), top);
    const x = n > 1 ? (i * width) / (n - 1) : width;
    run.push([r1(x), r1(height - (c / top) * height)]);
  }
  flush();
  return { segments };
}

// Dash pattern of a dashed series ({ dash: true }); dashed series are
// drawn as a line only, never filled, so they stay apart from a filled one
// without relying on colour.
const DASH_ARRAY = '5 3';

// seriesStroke gives the SVG stroke-dasharray of a series (null: solid).
export function seriesStroke(s) {
  return s?.dash ? DASH_ARRAY : null;
}

// seriesFilled reports whether the area under the series is filled.
export function seriesFilled(s) {
  return !!s?.fill && !s?.dash;
}

// num: up to two decimals, trailing zeros dropped, dot as the decimal separator.
function num(v) {
  return String(Math.round(v * 100) / 100);
}

// Byte rates share the unit of the axis maximum ("0.5 MB/s", "1 MB/s").
function label(v, unit, max) {
  if (unit === '%') return `${num(v)}%`;
  if (unit === 'GB') return `${num(v / GB)} GB`;
  const u = byteUnit(max);
  return `${num(v / u.div)} ${u.name}/s`;
}

// axisTicks gives the five Y-axis labels 0, ¼, ½, ¾ and max (bottom to top).
// Units: '%' (values in percent), 'GB' (values in bytes, binary GB) and
// 'B/s' (values in bytes per second, in the binary unit of max).
export function axisTicks(max, unit) {
  return [0, 1, 2, 3, 4].map((i) => {
    const value = (max * i) / 4;
    return { value, label: label(value, unit, max) };
  });
}

// Mantissas whose quarter has at most two significant digits.
const NICE = [1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10];

// Below one unit only these, so quarters keep two decimals.
const SMALL = [0.2, 0.4, 0.8, 1];

function nice(x) {
  if (x < 1) return SMALL.find((c) => c >= x - 1e-9);
  const p = 10 ** Math.floor(Math.log10(x));
  const m = x / p;
  return NICE.find((c) => c >= m - 1e-9) * p;
}

// niceMax rounds the largest value up to an axis maximum that divides into
// four round steps. Percent charts go to 100 at least; GB charts round in GB;
// rate charts round in the binary unit of the value (KB/s, MB/s, …) and
// span at least 1 KB/s.
export function niceMax(value, unit) {
  const v = Number.isFinite(value) && value > 0 ? value : 0;
  if (unit === '%') return v <= 100 ? 100 : nice(v); // more than one core
  if (unit === 'GB') return v === 0 ? GB : Math.round(nice(v / GB) * GB * 1e6) / 1e6;
  if (v <= KB) return KB;
  let { div } = byteUnit(v);
  let m = nice(v / div);
  // 1000+ of a unit reads better as 1 of the next one (1023 KB → 1 MB).
  if (m >= 1024) {
    div *= 1024;
    m = nice(v / div);
  }
  return Math.round(m * div * 1e6) / 1e6;
}

// formatValue formats one value in the chart's unit (screen reader label).
// A rate under 1 B/s that is not zero reads "< 1 B/s", never "0 B/s".
export function formatValue(v, unit) {
  if (typeof v !== 'number' || !Number.isFinite(v)) return DASH;
  if (unit === '%') return `${num(v < 10 ? v : Math.round(v))}%`;
  if (unit === 'GB') return formatBytes(v);
  if (v > 0 && v < 0.5) return '< 1 B/s';
  return formatRate(v);
}

// lastValue is the newest value that is not a gap, or null.
export function lastValue(points, field, kind) {
  for (let i = (points?.length || 0) - 1; i >= 0; i--) {
    const v = valueOf(points[i], field, kind);
    if (v !== null) return v;
  }
  return null;
}

// seriesMax is the largest non-gap value of the fields, or 0.
export function seriesMax(points, fields, kind) {
  let m = 0;
  for (const p of points || []) {
    for (const f of fields) {
      const v = valueOf(p, f, kind);
      if (v !== null && v > m) m = v;
    }
  }
  return m;
}

// appendSample adds a live sample (unix seconds t) to the newest end of the
// window: into the current bucket only if it is still empty, or as a new
// bucket, shifting the oldest out and filling any skipped buckets with
// gaps. A bucket that already has data (from the server or an earlier
// sample) is never changed. Returns the same array when nothing changes.
export function appendSample(points, step, t, values) {
  const n = points?.length || 0;
  if (!n || !values || !(step > 0)) return points;
  const bucket = Math.floor(t / step) * step;
  const last = points[n - 1];
  if (bucket < last.t) return points;
  if (bucket === last.t) {
    if (last.avg || last.max) return points;
    const out = points.slice();
    out[n - 1] = { t: bucket, avg: { ...values }, max: { ...values } };
    return out;
  }
  const gaps = Math.min((bucket - last.t) / step - 1, n - 1);
  const added = [];
  for (let i = gaps; i >= 1; i--) added.push({ t: bucket - i * step, avg: null, max: null });
  added.push({ t: bucket, avg: { ...values }, max: { ...values } });
  return points.concat(added).slice(-n);
}

// sumPoints adds up the averages of several targets, for an app with more than
// one container. There is no maximum: the sum of the maxima is not the maximum
// of the sum. A moment is a gap only when nothing is known about it.
export function sumPoints(results) {
  const later = (a, b) => ((b.points[0]?.t ?? 0) > (a.points[0]?.t ?? 0) ? b : a);
  const frame = results.reduce(later);
  const byTime = results.map((r) => new Map(r.points.map((p) => [p.t, p.avg])));
  const points = frame.points.map(({ t }) => {
    let avg = null;
    for (const m of byTime) {
      for (const [field, v] of Object.entries(m.get(t) || {})) {
        avg ??= {};
        avg[field] = (avg[field] || 0) + v;
      }
    }
    return { t, avg, max: null };
  });
  return { step: frame.step, points };
}

const TIME_FMT = {
  hour: { hour: '2-digit', minute: '2-digit' },
  day: { hour: '2-digit', minute: '2-digit' },
  week: { day: 'numeric', month: 'short' },
  month: { day: 'numeric', month: 'short' },
  year: { month: 'short', year: 'numeric' },
};

// timeLabel is the X-axis label for unix seconds t in the given range.
export function timeLabel(t, range) {
  return new Date(t * 1000).toLocaleString('en-GB', TIME_FMT[range] || TIME_FMT.hour);
}

const NAME_H = 13;

// lineNames places the names of the lines, right-aligned at the newest end:
// above the line where there is room, else below it, and never on top of each
// other. lines: [{ text, y }], y growing down; '' names are left out.
export function lineNames(lines, { top, bottom }) {
  const out = [];
  for (const l of lines.filter((l) => l.text).sort((a, b) => a.y - b.y)) {
    const above = l.y - 6;
    const below = l.y + 14;
    const last = out.at(-1)?.y ?? -Infinity;
    const fits = above - NAME_H >= top - 4 && above - last >= NAME_H;
    out.push({ text: l.text, y: Math.max(fits ? above : below, last + NAME_H) });
  }
  // Names pushed past the bottom move up together.
  for (let i = out.length - 1, limit = bottom - 2; i >= 0; i--, limit = out[i + 1].y - NAME_H) {
    out[i].y = Math.min(out[i].y, limit);
  }
  return out;
}

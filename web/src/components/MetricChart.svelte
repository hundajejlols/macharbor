<script module>
  import { api } from '../lib/api.js';
  import { sumPoints } from '../lib/chart.js';

  // Charts of one target ask for the same data at the same moment; share
  // the request while it is in flight.
  const inflight = new Map();
  // target may name several workloads, separated by commas: they are added up.
  function load(target, range) {
    const ids = target.split(',');
    return ids.length === 1 ? loadOne(target, range) : Promise.all(ids.map((id) => loadOne(id, range))).then(sumPoints);
  }

  function loadOne(target, range) {
    const key = `${target}|${range}`;
    let p = inflight.get(key);
    if (!p) {
      p = api.metrics(target, range).finally(() => inflight.delete(key));
      inflight.set(key, p);
    }
    return p;
  }
</script>

<script>
  // A metric history chart: inline SVG with a grid, Y-axis labels and time
  // labels; one line (optionally filled) per series, named next to the line.
  // sample: the newest live values (from SSE); appended in the hour view.
  // cadence: how often the server records the target (seconds); short
  // gaps it leaves between buckets are bridged instead of breaking the line.
  import { untrack } from 'svelte';
  import { KINDS, RANGES, appendSample, axisTicks, chartPaths, lineNames, formatValue, gapBuckets, lastValue, niceMax, seriesFilled, seriesMax, seriesStroke, timeLabel } from '../lib/chart.js';

  let {
    title,
    target = 'host',
    series, // [{ field, label, color, fill, dash, name }]; name: text at the line
    unit, // '%' | 'GB' | 'B/s'
    range = 'hour',
    kind = 'avg',
    sample = null,
    cadence = 10,
  } = $props();

  const REFRESH_MS = 60_000;
  const H = 150;
  const PAD = { l: 58, r: 10, t: 6, b: 20 };

  let data = $state(null); // { step, points }
  let skew = 0; // server minus browser clock, seconds (from the newest bucket)
  let loading = $state(true);
  let error = $state('');
  let width = $state(0);

  // Props that are spread from one object all count as changed with every live
  // sample. Compared by value, only another target or period clears the chart.
  const shownTarget = $derived(target);
  const shownRange = $derived(range);

  $effect(() => {
    const t = shownTarget;
    const r = shownRange;
    let alive = true;
    data = null;
    loading = true;
    error = '';
    const fetchNow = () =>
      load(t, r)
        .then((d) => {
          if (!alive) return;
          const pts = d?.points || [];
          const step = d?.step || 1;
          if (pts.length) skew = pts[pts.length - 1].t - Math.floor(Date.now() / 1000 / step) * step;
          data = { step, points: pts };
          error = '';
        })
        .catch((e) => {
          if (alive) error = e?.message || 'Read error';
        })
        .finally(() => {
          if (alive) loading = false;
        });
    fetchNow();
    const timer = setInterval(fetchNow, REFRESH_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  });

  // Live samples fill the hour view between refreshes.
  $effect(() => {
    const s = sample;
    if (!s || range !== 'hour') return;
    untrack(() => {
      if (!data) return;
      const pts = appendSample(data.points, data.step, Date.now() / 1000 + skew, s);
      if (pts !== data.points) data = { ...data, points: pts };
    });
  });

  const points = $derived(data?.points || []);
  const fields = $derived(series.map((s) => s.field));
  const latest = $derived(series.map((s) => lastValue(points, s.field, kind)));
  const empty = $derived(latest.every((v) => v === null));
  const max = $derived(niceMax(seriesMax(points, fields, kind), unit));
  const ticks = $derived(axisTicks(max, unit));

  const plotW = $derived(Math.max(width - PAD.l - PAD.r, 0));
  const plotH = H - PAD.t - PAD.b;
  // From the step of the data shown, so a live append (same step) never
  // changes it.
  const maxGap = $derived(gapBuckets(cadence, data?.step));
  const paths = $derived(
    series.map((s) => ({
      ...s,
      filled: seriesFilled(s),
      dasharray: seriesStroke(s),
      ...chartPaths(points, { width: plotW, height: plotH, max, field: s.field, kind, maxGap }),
    })),
  );

  // Five time labels (three on narrow charts), at evenly spaced points.
  const xLabels = $derived.by(() => {
    const n = points.length;
    if (n < 2) return [];
    const parts = plotW < 320 ? [0, 2, 4] : [0, 1, 2, 3, 4];
    return parts.map((i) => {
      const idx = Math.round((i * (n - 1)) / 4);
      return { x: (idx * plotW) / (n - 1), text: timeLabel(points[idx].t, range), anchor: i === 0 ? 'start' : i === 4 ? 'end' : 'middle' };
    });
  });

  const rangeLabel = $derived(RANGES.find((r) => r.value === range)?.label || range);
  const kindLabel = $derived(KINDS.find((k) => k.value === kind)?.label || kind);
  const ariaLabel = $derived(
    `${title}, ${rangeLabel.toLowerCase()}, ${kindLabel.toLowerCase()}. Latest value: ` +
      series.map((s, i) => `${s.label} ${formatValue(latest[i], unit)}`).join(', '),
  );

  const names = $derived(
    lineNames(
      series.map((s, i) => ({ text: s.name && latest[i] !== null ? s.name(formatValue(latest[i], unit)) : '', y: y(latest[i] ?? 0) })),
      { top: PAD.t, bottom: PAD.t + plotH },
    ),
  );

  const y = (v) => PAD.t + plotH - (v / max) * plotH;
</script>

<section>
  <h3>{title}</h3>
  <div class="plot" bind:clientWidth={width}>
    {#if loading && !data}
      <p class="state" role="status">Loading…</p>
    {:else if error && !data}
      <p class="state err" role="status">Could not load the chart: {error}</p>
    {:else if empty}
      <p class="state">No data for this period</p>
    {:else if width > 0}
      <svg {width} height={H} viewBox="0 0 {width} {H}" role="img" aria-label={ariaLabel}>
        {#each ticks as tk (tk.value)}
          <line class="grid" x1={PAD.l} x2={PAD.l + plotW} y1={y(tk.value)} y2={y(tk.value)} />
          <text class="ax" x={PAD.l - 6} y={y(tk.value) + 3.5} text-anchor="end">{tk.label}</text>
        {/each}
        {#each xLabels as xl (xl.x)}
          <text class="ax" x={PAD.l + xl.x} y={H - 5} text-anchor={xl.anchor}>{xl.text}</text>
        {/each}
        <g transform="translate({PAD.l},{PAD.t})">
          {#each paths as p (p.field)}
            {#each p.segments as seg, i (i)}
              {#if p.filled}<path class="area" d={seg.area} style:fill={p.color} />{/if}
              <path class="line" d={seg.line} style:stroke={p.color} stroke-dasharray={p.dasharray} />
            {/each}
          {/each}
        </g>
        {#each names as n (n.text)}
          <text class="ax name" x={PAD.l + plotW} y={n.y} text-anchor="end">{n.text}</text>
        {/each}
      </svg>
    {/if}
  </div>
  {#if error && data}
    <p class="err small" role="status">Could not refresh: {error}</p>
  {/if}
</section>

<style>
  section {
    min-width: 0;
  }
  h3 {
    margin-bottom: 8px;
    font-size: 13px;
    font-weight: 600;
  }
  .plot {
    height: 150px;
    min-width: 0;
  }
  svg {
    display: block;
  }
  .grid {
    stroke: var(--chart-grid);
    stroke-width: 1;
  }
  .ax {
    font-size: 11px;
    fill: var(--text-3);
  }
  .name {
    fill: var(--text-2);
  }
  .line {
    fill: none;
    stroke-width: 1.6;
    stroke-linejoin: round;
    stroke-linecap: round;
  }
  .area {
    fill-opacity: 0.18;
  }
  .state {
    display: grid;
    place-items: center;
    height: 100%;
    margin: 0;
    color: var(--text-3);
    font-size: 13px;
    text-align: center;
  }
  .err {
    color: var(--danger);
  }
  .small {
    margin: 6px 0 0;
    font-size: 12px;
  }
</style>

<script>
  // The charts of the Mac or of a device; target names it, see api.metrics.
  import ChartPicks from './ChartPicks.svelte';
  import MetricChart from './MetricChart.svelte';
  import { prefs } from '../lib/prefs.svelte.js';

  let { host: h, target = 'host' } = $props();

  // One choice of period and values drives all four charts.
  let range = $state(prefs.range);
  let kind = $state('avg');
  const hostSample = $derived(
    h ? { cpu: h.cpuPercent, memUsed: h.memUsed, memTotal: h.memTotal, diskUsed: h.diskUsed, diskTotal: h.diskTotal, rx: h.netRxBps, tx: h.netTxBps } : null,
  );
  const HOST_CADENCE = 10; // seconds between the server's samples
  const total = (v) => `${v} total`;
  const CHARTS = [
    { title: 'CPU', unit: '%', series: [{ field: 'cpu', label: 'CPU', color: 'var(--chart-cpu)', fill: true }] },
    {
      title: 'Memory',
      unit: 'GB',
      series: [
        { field: 'memUsed', label: 'Used', color: 'var(--chart-mem)', fill: true, name: () => 'used' },
        { field: 'memTotal', label: 'Total', color: 'var(--chart-total)', name: total },
      ],
    },
    {
      title: 'Network',
      unit: 'B/s',
      series: [
        { field: 'rx', label: 'In', color: 'var(--chart-rx)', fill: true, name: () => 'in' },
        { field: 'tx', label: 'Out', color: 'var(--chart-tx)', dash: true, name: () => 'out' },
      ],
    },
    {
      title: 'Disk',
      unit: 'GB',
      series: [
        { field: 'diskUsed', label: 'Used', color: 'var(--chart-disk)', fill: true, name: () => 'used' },
        { field: 'diskTotal', label: 'Total', color: 'var(--chart-total)', name: total },
      ],
    },
  ];
</script>

<section class="sec">
  <div class="sec-hd"><h2>History</h2><ChartPicks bind:range bind:kind /></div>
  <div class="charts">
    {#each CHARTS as c (c.title)}
      <MetricChart {...c} {target} {range} {kind} sample={hostSample} cadence={HOST_CADENCE} />
    {/each}
  </div>
</section>

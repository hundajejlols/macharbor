<script>
  // CPU and memory of an app over time; the containers of a project added up.
  import ChartPicks from './ChartPicks.svelte';
  import MetricChart from './MetricChart.svelte';
  import { appSample } from '../lib/apps.js';
  import { deviceOf } from '../lib/live.svelte.js';
  import { prefs } from '../lib/prefs.svelte.js';

  let { app } = $props();
  let range = $state(prefs.range);
  let kind = $state('avg');
  const measured = $derived(deviceOf(app)?.measured !== false);
  const many = $derived(app.items.length > 1);
  const chart = $derived({ target: app.items.map((w) => w.id).join(), range, kind: many ? 'avg' : kind, sample: appSample(app), cadence: 30 }); // the server samples workloads every 30 s
  const CPU = [{ field: 'cpu', label: 'CPU', color: 'var(--chart-cpu)', fill: true }];
  const MEM = [{ field: 'mem', label: 'Used', color: 'var(--chart-mem)', fill: true }];
</script>

<section class="sec">
  <div class="sec-hd"><h2>History</h2><ChartPicks bind:range bind:kind values={!many} /></div>
  <div class="charts">
    <MetricChart title="CPU" unit="%" series={CPU} {...chart} />
    {#if measured}<MetricChart title="Memory" unit="GB" series={MEM} {...chart} />{/if}
  </div>
</section>

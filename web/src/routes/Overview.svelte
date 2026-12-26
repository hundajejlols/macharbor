<script>
  import AppsTable from '../components/AppsTable.svelte';
  import ServerSetup from '../components/ServerSetup.svelte';
  import Programs from '../components/Programs.svelte';
  import BackupsTab from '../components/BackupsTab.svelte';
  import ChartPicks from '../components/ChartPicks.svelte';
  import Icon from '../components/Icon.svelte';
  import Menu from '../components/Menu.svelte';
  import MetricChart from '../components/MetricChart.svelte';
  import Tabs from '../components/Tabs.svelte';
  import Terminal from '../components/Terminal.svelte';
  import { buildApps, filterApps } from '../lib/apps.js';
  import { backupAttention, missedBackups } from '../lib/attention.js';
  import { backups } from '../lib/backups.svelte.js';
  import { HOST_CONSOLE_PATH } from '../lib/console.js';
  import { formatBytes, formatPercent, formatRate, formatRunning, percentOf } from '../lib/format.js';
  import { live } from '../lib/live.svelte.js';
  import { NODE_TABS, barPercent, engineDown, overviewEmptyState, pickNodeTab } from '../lib/overview.js';
  import { link, router } from '../lib/router.svelte.js';

  let { ondelete } = $props();
  let query = $state('');

  const tab = $derived(pickNodeTab(router.tab));
  // The shell starts on the first visit to its tab and is kept, hidden on the
  // other tabs, until another page is opened.
  let shellOpened = $state(false);
  $effect(() => {
    if (tab === 'shell') shellOpened = true;
  });

  const attention = $derived(backupAttention(backups.list));
  const failed = $derived(missedBackups(backups.list).length);
  const tabs = $derived(NODE_TABS.map((t) => (t.value === 'backups' && failed ? { ...t, tag: `${failed} failed` } : t)));

  const apps = $derived(buildApps(live.workloads));
  const shown = $derived(filterApps(apps, query));
  const emptyState = $derived(overviewEmptyState(live.engines, live.workloads));

  const h = $derived(live.host);
  const readings = $derived(
    h && [
      { name: 'CPU', percent: h.cpuPercent, rest: '' },
      { name: 'Memory', percent: percentOf(h.memUsed, h.memTotal), rest: `of ${formatBytes(h.memTotal)}` },
      { name: 'Disk', percent: percentOf(h.diskUsed, h.diskTotal), rest: `of ${formatBytes(h.diskTotal)}` },
    ],
  );

  // One choice of period and values drives all four charts.
  let range = $state('hour');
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

<main class="page">
  <div class="page-hd">
    <h1>{h ? h.hostname : 'This Mac'}</h1>
    {#if h && formatRunning(h.uptime)}<span class="quiet">running for {formatRunning(h.uptime)}</span>{/if}
  </div>
  <Tabs {tabs} current={tab} path="/" />

  {#if tab === 'overview'}
    {#if attention}
      <div class="banner strip" role="status">
        <Icon name="alert" />
        <p><strong>{attention.title}</strong> {attention.text}</p>
        <a class="btn" href="/?tab=backups" use:link>See backups</a>
      </div>
    {/if}
    {#if live.error}
      <div class="banner strip" role="alert"><Icon name="alert" /><p><strong>Could not read the current state.</strong> {live.error}</p></div>
    {/if}

    {#if readings}
      <dl class="mac">
        {#each readings as r (r.name)}
          <div>
            <dt>{r.name}</dt>
            <dd class="num">
              <b>{formatPercent(r.percent)}</b> {r.rest}
              <span class="bar" class:hot={r.percent >= 90} aria-hidden="true"><i style:width="{barPercent(r.percent)}%"></i></span>
            </dd>
          </div>
        {/each}
        <div>
          <dt>Network</dt>
          <dd class="num"><b>{formatRate(h.netRxBps)}</b> in, {formatRate(h.netTxBps)} out</dd>
        </div>
      </dl>
    {:else}
      <p class="quiet mac" role="status">Loading…</p>
    {/if}

    <section class="apps">
      <div class="sec-hd">
        <h2>Apps</h2>
        {#if live.loaded && !emptyState}
          <input class="input" type="search" placeholder="Filter" aria-label="Filter apps" autocomplete="off" bind:value={query} />
          <Menu class="btn btn-primary">
            {#snippet button()}<Icon name="plus" size={14} />New{/snippet}
            <a href="/new/container" use:link>Container</a>
            <a href="/new/compose" use:link>Compose project</a>
            <a href="/new/machine" use:link>Linux machine</a>
            <a href="/new/vm" use:link>Virtual machine</a>
          </Menu>
        {/if}
      </div>
      {#if !live.loaded}
        <p class="quiet" role="status">{live.error ? 'Could not load the apps. Trying again shortly…' : 'Loading the apps…'}</p>
      {:else if emptyState === 'engine-down'}
        {@const down = engineDown(live.engines, h?.hostname)}
        <div class="empty" role="status"><h3>{down.title}</h3><p>{down.text}</p>{#if down.install}<a class="btn btn-primary" href="/?tab=programs" use:link>Open Programs</a>{/if}</div>
      {:else if emptyState === 'empty'}
        <div class="empty">
          <h3>No apps yet</h3>
          <p>Create the first one from a Docker image. It shows up here with its port and an Open button.</p>
          <div class="ways">
            <a class="btn btn-primary" href="/new/container" use:link>New container</a>
            <a class="btn" href="/new/compose" use:link>Compose project</a>
            <a class="btn" href="/new/machine" use:link>Linux machine</a>
            <a class="btn" href="/new/vm" use:link>Virtual machine</a>
          </div>
        </div>
      {:else if shown.length === 0}
        <p role="status">No app matches “{query}”. <button class="btn btn-ghost" type="button" onclick={() => (query = '')}>Clear filter</button></p>
      {:else}
        <AppsTable apps={shown} {ondelete} />
      {/if}
    </section>

    <section class="sec">
      <div class="sec-hd"><h2>History</h2><ChartPicks bind:range bind:kind /></div>
      <div class="charts">
        {#each CHARTS as c (c.title)}
          <MetricChart {...c} {range} {kind} sample={hostSample} cadence={HOST_CADENCE} />
        {/each}
      </div>
    </section>
  {:else if tab === 'backups'}
    <div class="boxes"><BackupsTab /></div>
  {/if}
  {#if tab === 'server'}
    <div class="programs"><ServerSetup /></div>
  {/if}
  {#if tab === 'programs'}
    <div class="programs"><Programs /></div>
  {/if}
  {#if shellOpened}
    <div class="fill" hidden={tab !== 'shell'}><Terminal url={HOST_CONSOLE_PATH} active={true} /></div>
  {/if}
</main>

<style>
  .programs {
    max-width: 44rem;
  }
  .strip {
    align-items: center;
    gap: 12px;
    margin-bottom: 24px;
    padding: 8px 8px 8px 12px;
  }
  .strip p {
    flex: 1;
    min-width: 0;
    padding: 4px 0;
    overflow-wrap: anywhere;
  }
  .mac {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 24px;
    margin: 0 0 24px;
  }
  .mac dt {
    color: var(--text-3);
    font-size: 12px;
  }
  .mac dd {
    margin: 0;
    color: var(--text-2);
  }
  .mac b {
    color: var(--text);
    font-size: 15px;
    font-weight: 600;
  }
  .bar {
    display: block;
    height: 4px;
    margin-top: 8px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .bar.hot i {
    background: var(--state-warn);
  }
  .sec-hd .input {
    width: 200px;
  }
  .empty {
    max-width: 60ch;
    padding: 32px 0;
  }
  .empty h3 {
    font-size: 13px;
    font-weight: 600;
  }
  .empty p {
    margin: 4px 0 16px;
    color: var(--text-2);
  }
  .ways {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  @media (max-width: 720px) {
    .strip {
      flex-wrap: wrap;
    }
    .strip p {
      flex-basis: 70%;
    }
    .strip .btn {
      margin-left: 28px;
    }
    .mac {
      grid-template-columns: 1fr 1fr;
      gap: 16px;
    }
    .apps .sec-hd {
      flex-wrap: wrap;
    }
    .apps .sec-hd .input {
      order: 3;
      width: 100%;
    }
  }
</style>

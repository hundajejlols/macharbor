<script>
  import { untrack } from 'svelte';
  import Box from '../components/Box.svelte';
  import ConsoleLoginBox from '../components/ConsoleLoginBox.svelte';
  import Icon from '../components/Icon.svelte';
  import MetricChart from '../components/MetricChart.svelte';
  import StateBadge from '../components/StateBadge.svelte';
  import Terminal from '../components/Terminal.svelte';
  import ChartPicks from '../components/ChartPicks.svelte';
  import Tabs from '../components/Tabs.svelte';
  import WorkloadActions from '../components/WorkloadActions.svelte';
  import { api } from '../lib/api.js';
  import { canConsole, consolePath } from '../lib/console.js';
  import { live } from '../lib/live.svelte.js';
  import { link, router } from '../lib/router.svelte.js';
  import { detailHref, projectHref } from '../lib/match.js';
  import { detailTabs, hasStats, pickTab, workloadSample } from '../lib/detail.js';
  import { barPercent, engineName } from '../lib/overview.js';
  import { KIND_LABEL, formatBytes, formatPercent, parsePorts, percentOf } from '../lib/format.js';

  let { id, ondelete } = $props();

  const w = $derived(live.workloads.find((x) => x.id === id));
  const hostname = typeof location === 'undefined' ? '' : location.hostname;

  // Console for containers and machines, logs only for containers.
  const tabs = $derived(detailTabs(w));
  const current = $derived(pickTab(router.tab, w));

  let logs = $state('');
  let logsState = $state('idle'); // idle | loading | ok | unsupported | error
  let logsError = $state('');
  let logsAt = $state(null);
  let pre = $state();
  let seq = 0;
  let loadedFor = '';

  // The console is mounted on the first visit to its tab and then kept
  // (hidden on other tabs) until another object is opened.
  let consoleOpened = $state(false);

  async function loadLogs() {
    const mine = ++seq;
    logsState = 'loading';
    logsError = '';
    try {
      const text = await api.logs(id, 200);
      if (mine !== seq) return;
      logs = text;
      logsState = 'ok';
      logsAt = new Date();
      queueMicrotask(() => pre && (pre.scrollTop = pre.scrollHeight));
    } catch (e) {
      if (mine !== seq) return;
      if (e.status === 501) logsState = 'unsupported';
      else {
        logsState = 'error';
        logsError = e.message;
      }
    }
  }

  // Another object opened in the same page: start again.
  // Before rendering, so nothing (a console in particular) is built for the
  // new object from the old tab state and then torn down.
  $effect.pre(() => {
    id;
    untrack(() => {
      seq++;
      loadedFor = '';
      logs = '';
      logsState = 'idle';
      logsError = '';
      logsAt = null;
      consoleOpened = false;
    });
  });

  // Logs load on the first visit to the tab; "Refresh" reloads them.
  $effect(() => {
    if (current === 'logs' && w && loadedFor !== id) {
      loadedFor = id;
      untrack(loadLogs);
    }
  });

  $effect(() => {
    if (current === 'console') consoleOpened = true;
  });

  // The log view is recreated when the Logs tab is entered again; show the
  // newest lines, as after a load.
  $effect(() => {
    if (pre) pre.scrollTop = pre.scrollHeight;
  });

  const on = $derived(w?.state === 'running');
  // Live stats are known only for running objects that report them.
  const sample = $derived(workloadSample(w));
  const stats = $derived(hasStats(w));
  // RAM bar is relative to the host's memory, like on the overview.
  const memPct = $derived(stats && live.host ? percentOf(w.memBytes, live.host.memTotal) : NaN);

  // History charts: one period/value choice drives both.
  let range = $state('hour');
  let kind = $state('avg');
  // The server samples workloads every 30 s.
  const CADENCE = 30;
  const CPU = [{ field: 'cpu', label: 'CPU', color: 'var(--chart-cpu)', fill: true }];
  const MEM = [{ field: 'mem', label: 'Used', color: 'var(--chart-mem)', fill: true }];

  const time = (d) => d?.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
</script>

<main class="page">
  <div class="page-hd">
    {#if w}
      <h1>{w.name}</h1>
      <StateBadge state={w.state} />
      {#if w.composeProject}<span class="quiet">part of <a href={projectHref(w.composeProject)} use:link>{w.composeProject}</a></span>{/if}
      <div class="do"><WorkloadActions workload={w} {ondelete} labels /></div>
    {:else}
      <h1>{live.loaded ? 'Not found' : 'Loading…'}</h1>
    {/if}
  </div>

  {#if !live.loaded}
    <p class="quiet" role="status">Loading…</p>
  {:else if !w}
    <p>It may have been deleted. <a href="/" use:link>Back to the overview</a></p>
  {:else}
    <Tabs {tabs} {current} path={detailHref(id)} />
    <div class="boxes" class:gone={current === 'console'}>
      {#if current === 'summary'}
        <Box title="Information">
          <dl class="kv">
            {#if w.vmid > 0}
              <dt>ID</dt>
              <dd class="mono num">{w.vmid}</dd>
            {/if}
            <dt>Type</dt>
            <dd>{KIND_LABEL[w.kind] || w.kind}</dd>
            <dt>Engine</dt>
            <dd>{engineName(w.engine)}</dd>
            {#if w.image}<dt>Image</dt><dd class="mono wrap">{w.image}</dd>{/if}
            {#if w.composeProject}<dt>Compose project</dt><dd class="wrap">{w.composeProject}</dd>{/if}
            {#if w.kind === 'container'}
              <dt>Ports</dt>
              <dd class="ports num">
                {#each parsePorts(w.ports) as p (p.label)}
                  <span class="port">{#if p.host && !p.udp}<a href="http://{hostname}:{p.host}" target="_blank" rel="noopener noreferrer">{p.label} <Icon name="external" size={12} /></a>{:else}{p.label}{/if}</span>
                {:else}<span class="muted">no published ports</span>{/each}
              </dd>
            {/if}
            <dt>Created by MacHarbor</dt>
            <dd>{w.createdByTool ? 'yes' : 'no'}</dd>
            <dt>Engine ID</dt>
            <dd class="mono wrap id">{w.id}</dd>
          </dl>
        </Box>

        <Box title="Resources">
          <dl class="kv num">
            <dt>CPU usage</dt>
            <dd class="barrow">
              {#if stats}
                <span class="bar" class:hot={w.cpuPercent >= 90} aria-hidden="true"><i style:width="{barPercent(w.cpuPercent)}%"></i></span><span class="val">{formatPercent(w.cpuPercent)}</span>
              {:else}<span class="muted">—</span>{/if}
            </dd>
            <dt>Memory (RAM)</dt>
            <dd class="barrow">
              {#if stats}
                <span class="bar" class:hot={memPct >= 90} aria-hidden="true"><i style:width="{barPercent(memPct)}%"></i></span><span class="val">{formatBytes(w.memBytes)}{#if Number.isFinite(memPct)}{' '}({formatPercent(memPct)} of host memory){/if}</span>
              {:else}<span class="muted">—</span>{/if}
            </dd>
          </dl>
          {#if w.kind === 'machine'}
            <p class="note">Linux machines do not report CPU and RAM usage, so there is no history.</p>
          {:else if !on}
            <p class="note">The object is not running.</p>
          {/if}
        </Box>

        {#if canConsole(w)}
          {#key id}<ConsoleLoginBox workload={w} />{/key}
        {/if}

        {#if w.kind !== 'machine'}
          <section class="all">
            <div class="sec-hd"><h2>History</h2><ChartPicks bind:range bind:kind /></div>
            <div class="charts">
              <MetricChart title="CPU" target={w.id} unit="%" series={CPU} {range} {kind} {sample} cadence={CADENCE} />
              <MetricChart title="Memory" target={w.id} unit="GB" series={MEM} {range} {kind} {sample} cadence={CADENCE} />
            </div>
          </section>
        {/if}
      {:else if current === 'logs'}
        <Box title="Logs" meta="last 200 lines{logsAt ? ` · ${time(logsAt)}` : ''}" wide flush>
          {#snippet aside()}
            <button class="btn sm" type="button" onclick={loadLogs} disabled={logsState === 'loading'}>
              {#if logsState === 'loading'}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="refresh" size={14} />{/if}
              Refresh
            </button>
          {/snippet}
          {#if logsState === 'unsupported'}
            <p class="logs-msg">Logs are not available for this type</p>
          {:else if logsState === 'error'}
            <p class="alert" role="alert"><strong>Could not fetch the logs:</strong> {logsError}</p>
          {:else if (logsState === 'loading' || logsState === 'idle') && !logs}
            <p class="logs-msg" role="status">Loading logs…</p>
          {:else if logsState === 'ok' && !logs.trim()}
            <p class="logs-msg">No logs.</p>
          {:else}
            <!-- svelte-ignore a11y_no_noninteractive_tabindex (scrollable region must be keyboard-reachable) -->
            <pre bind:this={pre} tabindex="0" aria-label="Logs for {w.name}">{logs}</pre>
          {/if}
        </Box>
      {/if}
    </div>
    {#if current === 'console' && !on}<p>Start “{w.name}” to open a console.</p>{/if}
    {#if consoleOpened}
      {#key id}
        <div class="fill" hidden={current !== 'console'}><Terminal url={consolePath(id)} active={on} /></div>
      {/key}
    {/if}
  {/if}
</main>

<style>
  .all {
    grid-column: 1 / -1;
    margin-top: 12px;
  }
  .gone {
    display: none;
  }

  /* Key/value lists */
  .kv {
    display: grid;
    grid-template-columns: 150px minmax(0, 1fr);
    row-gap: 7px;
    column-gap: var(--sp-2);
    margin: 0;
    font-size: 12.5px;
  }
  .kv dt {
    color: var(--text-3);
  }
  .kv dd {
    margin: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    min-width: 0;
  }
  .kv dd.barrow {
    flex-wrap: nowrap;
  }
  .wrap {
    overflow-wrap: anywhere;
  }
  .id {
    color: var(--text-2);
  }
  .port a {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
  }
  .muted {
    color: var(--text-3);
  }
  .note {
    margin: 10px 0 0;
    font-size: 12px;
    color: var(--text-3);
  }

  /* Bars (decorative; the value is always next to them as text) */
  .bar {
    display: inline-block;
    flex: 0 1 180px;
    min-width: 60px;
    height: 12px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .val {
    min-width: 0;
  }
  .bar.hot i {
    background: var(--state-warn);
  }

  /* Logs */
  .sm {
    min-height: 1.7rem;
    padding: 0 0.6rem;
    font-size: 12px;
  }
  pre {
    margin: 0;
    max-height: 65vh;
    min-height: 12rem;
    overflow: auto;
    padding: var(--sp-3) var(--sp-4);
    background: var(--surface-2);
    border-radius: 0 0 var(--radius) var(--radius);
    font-size: 0.75rem;
    line-height: 1.55;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  pre:focus-visible {
    outline-offset: -2px;
  }
  .logs-msg {
    margin: 0;
    padding: var(--sp-5) var(--sp-4);
    color: var(--text-3);
  }
  .boxes :global(.alert) {
    margin: var(--sp-4);
  }

  @media (max-width: 720px) {
    .kv {
      grid-template-columns: 110px minmax(0, 1fr);
    }
    .do {
      width: 100%;
      margin-left: 0;
      justify-content: flex-start;
    }
  }
</style>

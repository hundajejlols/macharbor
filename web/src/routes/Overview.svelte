<script>
  import BackupsTab from '../components/BackupsTab.svelte';
  import Icon from '../components/Icon.svelte';
  import StateBadge from '../components/StateBadge.svelte';
  import Terminal from '../components/Terminal.svelte';
  import WorkloadActions from '../components/WorkloadActions.svelte';
  import { live } from '../lib/live.svelte.js';
  import { link } from '../lib/router.svelte.js';
  import { detailHref } from '../lib/match.js';
  import Box from '../components/Box.svelte';
  import MetricChart from '../components/MetricChart.svelte';
  import { HOST_CONSOLE_PATH } from '../lib/console.js';
  import { NODE_TABS, barPercent, engineName, engineStatus, overviewEmptyState } from '../lib/overview.js';
  import { hasStats } from '../lib/detail.js';
  import { compareWorkloads, matchesQuery } from '../lib/tree.js';
  import { KIND_LABEL, formatBytes, formatNet, formatPair, formatPercent, formatUptime, parsePorts, percentOf } from '../lib/format.js';

  let { ondelete } = $props();
  let query = $state('');

  // Sub-menu: local state, no routes. The shell is mounted on first visit and
  // kept (hidden on the other tabs) until navigating away from the Node page.
  let tab = $state('summary');
  let shellOpened = $state(false);
  const uid = $props.id();

  $effect(() => {
    if (tab === 'shell') shellOpened = true;
  });

  // Arrow keys move between the sub-menu tabs.
  function onTabKey(e) {
    const keys = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1, Home: 'first', End: 'last' };
    const k = keys[e.key];
    if (k === undefined) return;
    e.preventDefault();
    const i = NODE_TABS.findIndex((t) => t.value === tab);
    const n = NODE_TABS.length;
    const next = k === 'first' ? 0 : k === 'last' ? n - 1 : (i + k + n) % n;
    tab = NODE_TABS[next].value;
    document.getElementById(`${uid}-tab-${tab}`)?.focus();
  }

  const filtered = $derived.by(() => {
    const list = live.workloads.filter((w) => matchesQuery(w, query));
    return [...list].sort(compareWorkloads);
  });

  // Groups: compose projects (sorted), then everything else.
  const groups = $derived.by(() => {
    const byProject = new Map();
    const rest = [];
    for (const w of filtered) {
      if (w.composeProject) {
        if (!byProject.has(w.composeProject)) byProject.set(w.composeProject, []);
        byProject.get(w.composeProject).push(w);
      } else rest.push(w);
    }
    const out = [...byProject.keys()].sort((a, b) => a.localeCompare(b, 'en-GB')).map((p) => ({ key: 'p:' + p, project: p, items: byProject.get(p) }));
    if (rest.length) out.push({ key: 'rest', project: '', items: rest });
    return out;
  });

  const running = $derived(live.workloads.filter((w) => w.state === 'running').length);
  const unavailable = $derived(live.engines.filter((e) => !e.available));
  const emptyState = $derived(overviewEmptyState(live.engines, live.workloads));
  const showTable = $derived(live.loaded && emptyState === null && filtered.length > 0);

  const h = $derived(live.host);
  const memPct = $derived(h ? percentOf(h.memUsed, h.memTotal) : NaN);
  const diskPct = $derived(h ? percentOf(h.diskUsed, h.diskTotal) : NaN);
  // Workload RAM bars are relative to the host's memory.
  const memBar = (bytes) => barPercent(h ? percentOf(bytes, h.memTotal) : NaN);

  // History charts: one period/value choice (in the CPU box) drives all four.
  let range = $state('hour');
  let kind = $state('avg');
  const hostSample = $derived(
    h
      ? { cpu: h.cpuPercent, memUsed: h.memUsed, memTotal: h.memTotal, diskUsed: h.diskUsed, diskTotal: h.diskTotal, rx: h.netRxBps, tx: h.netTxBps }
      : null,
  );
  // The server samples the host every 10 s.
  const HOST_CADENCE = 10;
  const CPU = [{ field: 'cpu', label: 'CPU', color: 'var(--chart-cpu)', fill: true }];
  const MEM = [
    { field: 'memUsed', label: 'Used', color: 'var(--chart-mem)', fill: true },
    { field: 'memTotal', label: 'Total', color: 'var(--chart-total)' },
  ];
  const NET = [
    { field: 'rx', label: 'Received', color: 'var(--chart-rx)', fill: true },
    { field: 'tx', label: 'Sent', color: 'var(--chart-tx)', dash: true },
  ];
  const DISK = [
    { field: 'diskUsed', label: 'Used', color: 'var(--chart-disk)', fill: true },
    { field: 'diskTotal', label: 'Capacity', color: 'var(--chart-total)' },
  ];

  const hostname = typeof location === 'undefined' ? '' : location.hostname;
  const panelAddress = typeof location === 'undefined' ? '' : location.host;
</script>

<main class="node">
  <div class="node-hd">
    <h1>Node{#if h}{' '}“<span class="node-name" title={h.hostname}>{h.hostname}</span>”{/if}</h1>
  </div>

  <!-- svelte-ignore a11y_interactive_supports_focus (the tabs inside take focus) -->
  <div class="sub" role="tablist" aria-label="Node views" aria-orientation="vertical" onkeydown={onTabKey}>
    {#each NODE_TABS as t (t.value)}
      <button
        id="{uid}-tab-{t.value}"
        type="button"
        role="tab"
        class:on={tab === t.value}
        aria-selected={tab === t.value}
        aria-controls="{uid}-panel"
        tabindex={tab === t.value ? 0 : -1}
        onclick={() => (tab = t.value)}>{t.label}</button
      >
    {/each}
  </div>

  <div class="pane" class:console={tab === 'shell'} id="{uid}-panel" role="tabpanel" aria-labelledby="{uid}-tab-{tab}">
    {#if tab === 'summary'}
      {#if unavailable.length || live.error}
        <div class="banners">
          {#each unavailable as e (e.engine)}
            <div class="banner" role="alert">
              <Icon name="alert" />
              <div><strong>{engineName(e.engine)} is unavailable.</strong> {e.reason}</div>
            </div>
          {/each}
          {#if live.error}
            <div class="banner" role="alert"><Icon name="alert" /><div><strong>Read error:</strong> {live.error}</div></div>
          {/if}
        </div>
      {/if}

      <Box title="Status" meta={h ? `uptime: ${formatUptime(h.uptime)}` : ''}>
        {#if h}
          <dl class="kv num">
            <dt>CPU usage</dt>
            <dd><span class="bar big" class:hot={h.cpuPercent >= 90} aria-hidden="true"><i style:width="{barPercent(h.cpuPercent)}%"></i></span><span class="val">{formatPercent(h.cpuPercent)}</span></dd>
            <dt>Memory (RAM)</dt>
            <dd><span class="bar big" class:hot={memPct >= 90} aria-hidden="true"><i style:width="{barPercent(memPct)}%"></i></span><span class="val">{formatPercent(memPct)} ({formatPair(h.memUsed, h.memTotal)})</span></dd>
            <dt>Disk</dt>
            <dd><span class="bar big" class:hot={diskPct >= 90} aria-hidden="true"><i style:width="{barPercent(diskPct)}%"></i></span><span class="val">{formatPercent(diskPct)} ({formatPair(h.diskUsed, h.diskTotal)})</span></dd>
            <dt>Network</dt>
            <dd>{formatNet(h.netRxBps, h.netTxBps)}</dd>
          </dl>
        {:else}
          <p class="muted" role="status">Loading host data…</p>
        {/if}
      </Box>

      <Box title="Information">
        <dl class="kv">
          <dt>Hostname</dt>
          <dd class="trunc" title={h?.hostname}>{h ? h.hostname : '—'}</dd>
          {#if !live.loaded}
            <dt>Engines</dt>
            <dd class="muted">Loading…</dd>
          {:else}
            {#each live.engines as e (e.engine)}
              <dt>{engineName(e.engine)}</dt>
              <dd><span class:down={!e.available}>{engineStatus(e)}</span></dd>
            {:else}
              <dt>Engines</dt>
              <dd>—</dd>
            {/each}
          {/if}
          <dt>Panel address</dt>
          <dd class="mono trunc" title={panelAddress}>{panelAddress}</dd>
        </dl>
      </Box>

      <MetricChart title="CPU usage" unit="%" series={CPU} bind:range bind:kind controls sample={hostSample} cadence={HOST_CADENCE} />
      <MetricChart title="Memory" unit="GB" series={MEM} {range} {kind} sample={hostSample} cadence={HOST_CADENCE} />
      <MetricChart title="Network traffic" unit="B/s" series={NET} {range} {kind} sample={hostSample} cadence={HOST_CADENCE} />
      <MetricChart title="Disk" unit="GB" series={DISK} {range} {kind} sample={hostSample} cadence={HOST_CADENCE} />

      <Box title="Resources" meta={live.loaded ? `${running} of ${live.workloads.length} running` : ''} wide flush={showTable}>
        {#snippet aside()}
          {#if live.workloads.length > 0}
            <div class="search">
              <label for="filter" class="sr-only">Filter objects</label>
              <Icon name="search" size={14} />
              <input id="filter" class="input" type="search" placeholder="Filter…" bind:value={query} autocomplete="off" />
            </div>
          {/if}
        {/snippet}

        {#if !live.loaded && live.error}
          <div class="state-box">Could not load the object list. Retrying shortly…</div>
        {:else if !live.loaded}
          <div class="state-box" role="status">
            <span class="spinner" aria-hidden="true"></span> Loading the object list…
          </div>
        {:else if emptyState === 'engine-down'}
          <div class="state-box" role="status">Engine unavailable — the list will appear once OrbStack is running.</div>
        {:else if emptyState === 'empty'}
          <div class="empty">
            <Icon name="box" size={28} />
            <h3>No containers yet. Create your first one.</h3>
            <p class="hint">Run an app from a Docker image or a Compose file, or create a Linux machine.</p>
            <div class="empty-actions">
              <a class="btn btn-primary" href="/new/container" use:link><Icon name="plus" size={14} />Container</a>
              <a class="btn" href="/new/compose" use:link><Icon name="layers" size={14} />From a Compose file</a>
              <a class="btn" href="/new/machine" use:link><Icon name="terminal" size={14} />Linux machine</a>
            </div>
          </div>
        {:else if filtered.length === 0}
          <div class="state-box">No objects match “{query}”. <button class="btn btn-ghost" type="button" onclick={() => (query = '')}>Clear filter</button></div>
        {:else}
          <!-- Scrolls sideways inside the box on narrow screens; focusable so
               the keyboard can scroll it too. -->
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          <div class="scroll" role="region" aria-label="Resource table" tabindex="0">
            <table>
              <caption class="sr-only">Containers and machines</caption>
              <thead>
                <tr>
                  <th scope="col" class="c-id">ID</th>
                  <th scope="col" class="c-name">Name</th>
                  <th scope="col">Type</th>
                  <th scope="col">Project</th>
                  <th scope="col">CPU</th>
                  <th scope="col">RAM</th>
                  <th scope="col">Ports</th>
                  <th scope="col" class="r"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              {#each groups as g (g.key)}
                <tbody>
                  {#if g.project || groups.length > 1}
                    <tr class="group">
                      <th scope="rowgroup" colspan="8">
                        {#if g.project}<Icon name="layers" size={13} /> <span>{g.project}</span> <span class="gmeta">Compose · {g.items.length}</span>{:else}<span>Other</span> <span class="gmeta">{g.items.length}</span>{/if}
                      </th>
                    </tr>
                  {/if}
                  {#each g.items as w (w.id)}
                    {@const stats = hasStats(w)}
                    <tr class="row">
                      <td class="c-id mono num">{w.vmid || '—'}</td>
                      <td class="c-name">
                        <a class="name" href={detailHref(w.id)} use:link title={w.name}>{w.name}</a>
                        <span class="meta">
                          <StateBadge state={w.state} />
                          {#if w.image}<span class="image mono" title={w.image}>{w.image}</span>{/if}
                        </span>
                      </td>
                      <td class="muted nowrap">{KIND_LABEL[w.kind] || w.kind}</td>
                      <td class="c-project">
                        {#if w.composeProject}<span class="trunc" title={w.composeProject}>{w.composeProject}</span>{:else}<span class="muted">—</span>{/if}
                      </td>
                      <td class="num nowrap">
                        {#if stats}<span class="bar" aria-hidden="true"><i style:width="{barPercent(w.cpuPercent)}%"></i></span>{formatPercent(w.cpuPercent)}{:else}<span class="muted">—</span>{/if}
                      </td>
                      <td class="num nowrap">
                        {#if stats}<span class="bar" aria-hidden="true"><i style:width="{memBar(w.memBytes)}%"></i></span>{formatBytes(w.memBytes)}{:else}<span class="muted">—</span>{/if}
                      </td>
                      <td class="ports num">
                        {#each parsePorts(w.ports).slice(0, 3) as p (p.label)}
                          {#if p.host}<a href="http://{hostname}:{p.host}" target="_blank" rel="noopener noreferrer" title="Open port {p.host}">:{p.host}</a>{:else}<span class="muted">{p.container}</span>{/if}
                        {:else}<span class="muted">—</span>{/each}
                      </td>
                      <td class="r c-actions"><WorkloadActions workload={w} {ondelete} /></td>
                    </tr>
                  {/each}
                </tbody>
              {/each}
            </table>
          </div>
        {/if}
      </Box>
    {:else if tab === 'backups'}
      <BackupsTab />
    {/if}
    {#if shellOpened}
      <div class="console-wrap" hidden={tab !== 'shell'}>
        <Terminal url={HOST_CONSOLE_PATH} active={true} />
      </div>
    {/if}
  </div>
</main>

<style>
  .node {
    display: grid;
    grid-template-columns: 190px minmax(0, 1fr);
    grid-template-rows: auto 1fr;
    min-height: calc(100vh - var(--chrome-h, 0px));
  }
  .node-hd {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    min-width: 0;
    padding: 8px 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  h1 {
    font-size: 15px;
    font-weight: 600;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    padding: 6px 0;
    background: var(--surface-2);
    border-right: 1px solid var(--border);
  }
  .sub button {
    padding: 6px 14px;
    border: 0;
    background: none;
    font: inherit;
    text-align: left;
    color: var(--text-2);
    cursor: pointer;
  }
  .sub button:hover {
    background: var(--surface-hover);
  }
  .sub button:focus-visible {
    outline-offset: -2px;
  }
  .sub button.on {
    padding-left: 11px;
    border-left: 3px solid var(--accent);
    background: var(--selected);
    color: var(--selected-text);
    font-weight: 600;
  }
  .pane {
    min-width: 0;
    padding: 12px;
    display: grid;
    gap: 12px;
    /* Two box columns where they fit. */
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 26rem), 1fr));
    align-content: start;
  }
  /* Shell: the terminal fills the rest of the page. */
  .pane.console {
    display: flex;
    flex-direction: column;
  }
  .console-wrap {
    display: flex;
    flex-direction: column;
    flex: 1 1 0;
    min-width: 0;
  }
  .console-wrap[hidden] {
    display: none;
  }
  .banners {
    grid-column: 1 / -1;
    display: grid;
    gap: var(--sp-2);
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
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .trunc {
    display: block;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .down {
    color: var(--warn);
  }
  .muted {
    color: var(--text-3);
  }

  /* Bars (decorative; the value is always next to them as text) */
  .bar {
    display: inline-block;
    flex: none;
    width: 70px;
    height: 9px;
    margin-right: 6px;
    vertical-align: middle;
    overflow: hidden;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .bar.big {
    flex: 0 1 180px;
    min-width: 60px;
    width: auto;
    height: 12px;
    margin-right: 0;
  }
  .val {
    white-space: nowrap;
  }
  .bar.hot i {
    background: var(--state-warn);
  }

  /* Resources header filter */
  .search {
    position: relative;
    display: flex;
    align-items: center;
    color: var(--text-3);
  }
  .search :global(.icon) {
    position: absolute;
    left: 0.55rem;
    pointer-events: none;
  }
  .search .input {
    min-height: 1.7rem;
    width: 12rem;
    padding: 0.2rem 0.5rem 0.2rem 1.8rem;
    font-size: 12px;
  }

  .state-box {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-3);
    padding: var(--sp-3);
    color: var(--text-2);
  }
  .empty {
    display: grid;
    justify-items: center;
    gap: var(--sp-3);
    padding: var(--sp-5) var(--sp-4);
    text-align: center;
    color: var(--text-3);
  }
  .empty h3 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
    color: var(--text);
  }
  .empty-actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-2);
    justify-content: center;
    margin-top: var(--sp-2);
  }

  /* Resource table */
  .scroll {
    position: relative;
    overflow-x: auto;
  }
  .scroll:focus-visible {
    outline-offset: -2px;
  }
  table {
    width: 100%;
    min-width: 820px;
    border-collapse: collapse;
    font-size: 12.5px;
  }
  th,
  td {
    padding: 5px 8px;
    text-align: left;
    vertical-align: middle;
  }
  thead th {
    font-weight: 600;
    color: var(--text-2);
    background: var(--box-head);
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }
  .r {
    text-align: right;
  }
  .nowrap {
    white-space: nowrap;
  }
  .row td {
    border-bottom: 1px solid var(--box-head-border);
  }
  .row:hover td {
    background: var(--surface-hover);
  }
  .group th {
    padding-top: 8px;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--box-head-border);
    font-weight: 600;
    color: var(--text-2);
  }
  .group th :global(.icon) {
    display: inline-block;
    vertical-align: -2px;
  }
  .gmeta {
    font-weight: 400;
    color: var(--text-3);
    margin-left: 0.25rem;
  }
  .c-id {
    width: 1%;
    white-space: nowrap;
    color: var(--text-2);
  }
  .c-name {
    width: 30%;
    max-width: 22rem;
  }
  .name {
    display: block;
    max-width: 22rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
    color: var(--text);
  }
  .name:hover {
    color: var(--link);
  }
  .meta {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    min-width: 0;
    max-width: 22rem;
    font-size: var(--fs-xs);
  }
  .meta :global(.state) {
    font-size: var(--fs-xs);
  }
  .image {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-3);
  }
  .c-project .trunc {
    max-width: 12rem;
  }
  .ports {
    white-space: nowrap;
  }
  .ports a + a,
  .ports a + span,
  .ports span + a {
    margin-left: 0.4rem;
  }
  .c-actions {
    width: 1%;
    white-space: nowrap;
  }
  /* One line of buttons per row (Detail keeps the component's wrapping). */
  .c-actions :global(.actions) {
    flex-wrap: nowrap;
  }

  /* Phones: the sub-menu becomes a strip above the boxes. */
  @media (max-width: 720px) {
    .node {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: auto auto 1fr;
    }
    .sub {
      flex-direction: row;
      padding: 0;
      border-right: 0;
      border-bottom: 1px solid var(--border);
    }
    .sub button.on {
      padding-left: 14px;
      border-left: 0;
      box-shadow: inset 0 -3px 0 var(--accent);
    }
    .pane {
      padding: var(--sp-2);
      gap: var(--sp-2);
    }
    .kv {
      grid-template-columns: 110px minmax(0, 1fr);
    }
  }

  /* Narrow screens: the terminal takes the full width. */
  @media (max-width: 640px) {
    .pane.console {
      padding-inline: 0;
    }
  }
</style>

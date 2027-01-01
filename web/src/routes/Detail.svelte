<script>
  import { untrack } from 'svelte';
  import AppAddress from '../components/AppAddress.svelte';
  import AppBackups from '../components/AppBackups.svelte';
  import AppDetails from '../components/AppDetails.svelte';
  import AppHeader from '../components/AppHeader.svelte';
  import AppHistory from '../components/AppHistory.svelte';
  import Box from '../components/Box.svelte';
  import ConsoleLoginBox from '../components/ConsoleLoginBox.svelte';
  import DeviceNote from '../components/DeviceNote.svelte';
  import Display from '../components/Display.svelte';
  import Icon from '../components/Icon.svelte';
  import Terminal from '../components/Terminal.svelte';
  import VMOptions from '../components/VMOptions.svelte';
  import Tabs from '../components/Tabs.svelte';
  import { api } from '../lib/api.js';
  import { canBackUp } from '../lib/backups.js';
  import { buildApps } from '../lib/apps.js';
  import { canConsole, consolePath } from '../lib/console.js';
  import { allWorkloads, deviceOf, live, macName } from '../lib/live.svelte.js';
  import { deviceGone, inDevice, splitRef } from '../lib/devices.js';
  import { link, router } from '../lib/router.svelte.js';
  import { detailHref, projectHref } from '../lib/match.js';
  import { detailTabs, hasStats, pickTab } from '../lib/detail.js';
  import { watchDetails } from '../lib/details.svelte.js';
  import { formatBytes, formatPercent, percentOf } from '../lib/format.js';
  import { runAppAction } from '../lib/workload-actions.svelte.js';

  let { id, ondelete } = $props();

  const w = $derived(allWorkloads().find((x) => x.id === id));
  const device = $derived(deviceOf(splitRef(id)));
  const gone = $derived(deviceGone(device));
  const host = $derived(device ? device.host : live.host);
  // This one object as an app, also when it belongs to a project.
  const app = $derived(w && { ...buildApps([{ ...w, composeProject: '' }])[0], items: [w] });
  const details = watchDetails(() => app);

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

  // The console and display are mounted on the first visit to their tabs and
  // kept (hidden on other tabs) until another object is opened (or the VM stops).
  let consoleOpened = $state(false);
  let displayOpened = $state(false);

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
      displayOpened = false;
    });
  });

  // Logs load on the first visit to the tab; "Refresh" reloads them.
  $effect(() => {
    if (current === 'logs' && w && !gone && loadedFor !== id) {
      loadedFor = id;
      untrack(loadLogs);
    }
  });

  $effect(() => {
    if (current === 'console') consoleOpened = true;
  });

  $effect(() => {
    if (!on) displayOpened = false;
    else if (current === 'display') displayOpened = true;
  });

  // The log view is recreated when the Logs tab is entered again; show the
  // newest lines, as after a load.
  $effect(() => {
    if (pre) pre.scrollTop = pre.scrollHeight;
  });

  const on = $derived(w?.state === 'running' && !gone);
  // Machines report no readings, and nothing does while it is stopped.
  const memPct = $derived(hasStats(w) && host && w.memBytes !== null ? percentOf(w.memBytes, host.memTotal) : NaN);

  const time = (d) => d?.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
</script>

<main class="page">
  {#if !w}
    <div class="page-hd line"><h1>{live.loaded && !(device && !device.listed) ? 'Not found' : 'Loading…'}</h1></div>
    {#if device && !device.listed}<DeviceNote {device} />{:else if live.loaded}<p>It may have been deleted. <a href="/" use:link>Back to the overview</a></p>{/if}
  {:else}
    <AppHeader {app} details={details.value} {ondelete}>
      {#if w.composeProject}<span class="quiet">part of <a href={projectHref(inDevice(w.device, w.composeProject))} use:link>{w.composeProject}</a></span>{/if}
    </AppHeader>
    <Tabs {tabs} {current} path={detailHref(id)} />
    {#if device}<DeviceNote {device} />{/if}
    {#if current === 'summary'}
      {#if !gone}<AppAddress {app} />{/if}
      {#if w.kind === 'vm'}
        <div class="sum-grid">
          <AppDetails {app} details={details.value} part="card" />
          <div class="sum-side">
            {#key id}<VMOptions workload={w} />{/key}
            <AppBackups {app} />
            {#if canConsole(w)}
              {#key id}<ConsoleLoginBox workload={w} />{/key}
            {/if}
            <AppDetails {app} details={details.value} part="technical" />
          </div>
        </div>
      {:else}
        {#if hasStats(w) && !gone}
          <p class="now num"><span>CPU <b>{formatPercent(w.cpuPercent)}</b></span> <span>Memory {#if w.memBytes === null}<b>Not measured</b>{:else}<b>{formatBytes(w.memBytes)}</b>{#if Number.isFinite(memPct)}, {formatPercent(memPct)} of {device?.name ?? 'this Mac'}{/if}{/if}</span></p>
          {#if w.memBytes === null}<p class="hint">Memory accounting is off on {device?.name ?? macName()}.</p>{/if}
        {/if}
        {#if canConsole(w) && !device}
          {#key id}<ConsoleLoginBox workload={w} />{/key}
        {/if}
        <!-- The backups of a project are on its own page. -->
        {#if canBackUp(w) && !w.composeProject}<AppBackups {app} />{/if}
        {#if w.kind !== 'machine' && !gone}
          {#key id}<AppHistory {app} />{/key}
        {/if}
        <AppDetails {app} details={details.value} />
      {/if}
    {:else if current === 'logs' && !gone}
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
    {#if current === 'display' && !on}<p>Start “{w.name}” to open its display.</p>{/if}
    {#if displayOpened && on}
      {#key id}
        <div class="fill" hidden={current !== 'display'}>
          <Display
            {id}
            active={on}
            hasDisplay={w.hasDisplay}
            engine={w.engine}
            name={w.name}
            onRestart={() => runAppAction(app, 'restart')}
          />
        </div>
      {/key}
    {/if}
    {#if current === 'console' && !on && !gone}<p>Start “{w.name}” to open a console.</p>{/if}
    {#if consoleOpened}
      {#key id}
        <div class="fill" hidden={current !== 'console'}><Terminal url={consolePath(id)} active={on} /></div>
      {/key}
    {/if}
  {/if}
</main>

<style>
  .now {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 24px;
    margin-bottom: 24px;
    color: var(--text-2);
  }
  .now b {
    color: var(--text);
    font-size: 15px;
    font-weight: 600;
  }
  .sum-grid {
    display: grid;
    grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
    gap: 24px;
    align-items: start;
  }
  .sum-side {
    display: grid;
    gap: 24px;
  }
  @media (max-width: 720px) {
    .sum-grid {
      grid-template-columns: minmax(0, 1fr);
    }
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
</style>

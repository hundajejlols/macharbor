<script>
  // One row per app: the port first, then the name, the readings, one named
  // button and the other actions.
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';
  import { appCanRun, mainAction, mainPort, partsLine, stateLabel } from '../lib/apps.js';
  import { canBackUp } from '../lib/backups.js';
  import { openBackup } from '../lib/backups.svelte.js';
  import { detailTabs } from '../lib/detail.js';
  import { formatBytes, formatPercent } from '../lib/format.js';
  import { detailHref } from '../lib/match.js';
  import { hostFor } from '../lib/live.svelte.js';
  import { link } from '../lib/router.svelte.js';
  import { ACTIONS, pending, runAppAction } from '../lib/workload-actions.svelte.js';

  // stale: the last known apps of a device that does not answer.
  let { apps, ondelete, stale = false } = $props();
</script>

{#snippet unknown(what)}<span class="none"><span aria-hidden="true">–</span><span class="sr-only">no {what}</span></span>{/snippet}

<table class:stale>
  <thead>
    <tr>
      <th scope="col" class="p">Port</th>
      <th scope="col">Name</th>
      <th scope="col" class="v">CPU</th>
      <th scope="col" class="v">Memory</th>
      <th scope="col"><span class="sr-only">Open</span></th>
      <th scope="col"><span class="sr-only">Actions</span></th>
    </tr>
  </thead>
  <tbody>
    {#each apps as app (app.id)}
      {@const port = mainPort(app)}
      {@const main = mainAction(app)}
      {@const label = stateLabel(app)}
      {@const under = partsLine(app, port?.port)}
      {@const busy = pending[app.id]}
      {@const only = app.items.length === 1 ? app.items[0] : null}
      <tr class:off={!port?.live || stale}>
        <td class="p num">{#if port}{port.port}{:else}{@render unknown('port')}{/if}</td>
        <td class="n">
          <a class="nm" href={app.href} use:link>{app.name}</a>{#if label}<span class="tag">{stale && label === 'Stopped' ? 'Was stopped' : label}</span>{/if}
          {#if under}<span class="parts">{under}</span>{/if}
        </td>
        <td class="v num">{#if stale || app.cpu === null}{@render unknown('CPU reading')}{:else}{formatPercent(app.cpu)}{/if}</td>
        <td class="v num">{#if stale || app.mem === null}{@render unknown('memory reading')}{:else}{formatBytes(app.mem)}{/if}</td>
        <td class="g">
          {#if stale}{:else if main === 'open'}
            <a class="btn go" href="http://{hostFor(app)}:{port.port}" target="_blank" rel="noopener noreferrer" aria-label="Open {app.name} on port {port.port}"><Icon name="external" size={14} />Open</a>
          {:else if main === 'start'}
            <button class="btn go" type="button" aria-label="Start {app.name}" disabled={!!busy} onclick={() => runAppAction(app, 'start')}
              >{#if busy === 'start'}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="play" size={14} />{/if}Start</button
            >
          {:else if main === 'display'}
            <a class="btn go" href="{app.href}?tab=display" use:link aria-label="Open the display of {app.name}"><Icon name="display" size={14} />Display</a>
          {:else if main === 'console'}
            <a class="btn go" href="{only ? detailHref(only.id) : app.href}?tab=console" use:link aria-label="Open the console of {app.name}"><Icon name="terminal" size={14} />Console</a>
          {:else}
            <a class="btn go" href={app.href} use:link aria-label="Details of {app.name}">Details</a>
          {/if}
        </td>
        <td class="acts">
          {#if !stale}
          {#each ['stop', 'restart'] as a (a)}
            <button class="icon-btn wide" type="button" title={ACTIONS[a].label} aria-label="{ACTIONS[a].label} {app.name}" disabled={!!busy || !appCanRun(app, a)} onclick={() => runAppAction(app, a)}
              >{#if busy === a}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name={a} />{/if}</button
            >
          {/each}
          {#if canBackUp(app.items[0])}
            <button class="icon-btn wide" type="button" title="Back up now" aria-label="Back up {app.name}" disabled={!!busy} onclick={() => openBackup(app.items[0])}><Icon name="archive" /></button>
          {/if}
          <Menu class="icon-btn" label="More actions for {app.name}" title="More">
            {#snippet button()}{#if busy}<span class="spinner narrow" aria-hidden="true"></span><span class="wide"><Icon name="more" /></span>{:else}<Icon name="more" />{/if}{/snippet}
            {#if main !== 'start' && appCanRun(app, 'start')}<button type="button" disabled={!!busy} onclick={() => runAppAction(app, 'start')}><Icon name="play" />Start</button>{/if}
            {#each ['stop', 'restart'] as a (a)}
              {#if appCanRun(app, a)}<button class="narrow" type="button" disabled={!!busy} onclick={() => runAppAction(app, a)}><Icon name={a} />{ACTIONS[a].label}</button>{/if}
            {/each}
            {#if canBackUp(app.items[0])}<button class="narrow" type="button" disabled={!!busy} onclick={() => openBackup(app.items[0])}><Icon name="archive" />Back up now</button>{/if}
            {#if only}
              {#each detailTabs(only).slice(1) as t (t.value)}
                <a href="{app.href}?tab={t.value}" use:link><Icon name={t.value === 'logs' ? 'logs' : t.value === 'display' ? 'display' : 'terminal'} />{t.label}</a>
              {/each}
            {:else}
              <a href={app.href} use:link><Icon name="layers" />Containers</a>
            {/if}
            <button class="del" type="button" disabled={!!busy} onclick={() => ondelete(app.kind === 'compose' ? app : only)}><Icon name="trash" />Delete</button>
          </Menu>
          {#if busy}<span class="sr-only" role="status">{ACTIONS[busy].label}: in progress</span>{/if}
          {/if}
        </td>
      </tr>
    {/each}
  </tbody>
</table>

<style>
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    color: var(--text-3);
    font-size: 12px;
    font-weight: 400;
    text-align: left;
  }
  td {
    padding: 8px;
    border-bottom: 1px solid var(--box-head-border);
    vertical-align: middle;
  }
  tbody tr:hover td {
    background: var(--surface-hover);
  }
  .p {
    width: 80px;
    padding-left: 0;
    white-space: nowrap;
  }
  td.p {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .off td.p,
  .none {
    color: var(--text-3);
    font-weight: 400;
  }
  .nm {
    display: inline-block;
    margin-right: 8px;
    padding: 4px 0;
    color: var(--text);
    font-size: 15px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .stale .nm {
    color: var(--text-3);
  }
  .nm:hover {
    color: var(--link);
  }
  .parts {
    display: block;
    color: var(--text-3);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  th.v,
  .v {
    width: 88px;
    text-align: right;
    white-space: nowrap;
  }
  .g {
    width: 128px;
    text-align: right;
  }
  .go {
    min-width: 104px;
    color: var(--link);
  }
  .acts {
    width: 1%;
    padding-right: 0;
    white-space: nowrap;
    text-align: right;
  }
  .acts :global(.icon-btn) {
    vertical-align: middle;
  }
  .narrow,
  .acts :global(.menu .narrow) {
    display: none;
  }
  /* Phones: the port, the name, the main button and "More" with the rest. */
  @media (max-width: 720px) {
    thead {
      display: none;
    }
    tr {
      display: grid;
      grid-template-columns: 64px minmax(0, 1fr) auto 44px;
      align-items: center;
      gap: 0 4px;
      padding: 8px 0;
      border-bottom: 1px solid var(--box-head-border);
    }
    td {
      width: auto !important;
      padding: 0;
      border: 0;
    }
    .nm {
      padding: 8px 0;
    }
    .v,
    .acts > .icon-btn.wide,
    .acts .wide {
      display: none;
    }
    .go {
      min-width: 0;
    }
    .acts {
      margin-right: -8px;
    }
    .narrow {
      display: inline-block;
    }
    .acts :global(.menu .narrow) {
      display: flex;
    }
  }
</style>

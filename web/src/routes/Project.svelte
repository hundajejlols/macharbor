<script>
  // A Compose project as one app: its address and its containers.
  import Icon from '../components/Icon.svelte';
  import Menu from '../components/Menu.svelte';
  import { appCanRun, appPorts, buildApps, mainPort, stateLabel } from '../lib/apps.js';
  import { openBackup } from '../lib/backups.svelte.js';
  import { hasStats } from '../lib/detail.js';
  import { formatBytes, formatPercent } from '../lib/format.js';
  import { live } from '../lib/live.svelte.js';
  import { detailHref } from '../lib/match.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link } from '../lib/router.svelte.js';
  import { ACTIONS, pending, runAppAction } from '../lib/workload-actions.svelte.js';

  let { name } = $props();
  const app = $derived(buildApps(live.workloads.filter((w) => w.kind === 'container' && w.composeProject === name))[0]);
  const main = $derived(app && mainPort(app));
  const label = $derived(app ? stateLabel(app) : '');
  const busy = $derived(pending[app?.id]);
  const actions = $derived(app ? ['start', 'stop', 'restart'].filter((a) => appCanRun(app, a)) : []);
  const ports = $derived(app ? appPorts(app) : []);
  const hostname = typeof location === 'undefined' ? '' : location.hostname;

  async function copy(port) {
    try {
      await navigator.clipboard.writeText(`http://${hostname}:${port}`);
      notify('Address copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

<main class="page">
  <div class="page-hd line">
    <h1>{name}</h1>
    {#if label}<span class="tag">{label}</span>{/if}
    {#if app}
      <div class="do">
        {#each actions as a (a)}
          <button class="btn" type="button" disabled={!!busy} onclick={() => runAppAction(app, a)}
            >{#if busy === a}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name={a === 'start' ? 'play' : a} size={14} />{/if}{ACTIONS[a].label}</button
          >
        {/each}
        <Menu class="icon-btn" label="More actions" title="More">
          {#snippet button()}<Icon name="more" />{/snippet}
          <button type="button" disabled={!!busy} onclick={() => openBackup(app.items[0])}><Icon name="archive" />Back up now</button>
        </Menu>
      </div>
    {/if}
  </div>

  {#if !live.loaded}
    <p class="quiet" role="status">Loading…</p>
  {:else if !app}
    <p>There is no app with this name. It may have been deleted. <a href="/" use:link>Back to the overview</a></p>
  {:else}
    {#if ports.length}
      <ul class="addrs">
        {#each ports as { port, live: on } (port)}
          <li>
            <span class="c">
              {#if on}<a class="u num" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer">{hostname}:<b>{port}</b></a>
              {:else}<span class="u num off">{hostname}:<b>{port}</b></span>{/if}
              <button class="icon-btn" type="button" title="Copy address" aria-label="Copy address with port {port}" onclick={() => copy(port)}><Icon name="copy" /></button>
            </span>
            {#if on && port === main.port}
              <a class="btn btn-primary open" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} />Open {name}</a>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    <section>
      <div class="sec-hd"><h2>Containers</h2></div>
      <table>
        <thead>
          <tr><th scope="col">Name</th><th scope="col" class="v">CPU</th><th scope="col" class="v">Memory</th><th scope="col"><span class="sr-only">Actions</span></th></tr>
        </thead>
        <tbody>
          {#each app.items as w (w.id)}
            {@const part = stateLabel({ items: [w] })}
            <tr>
              <td><a class="nm" href={detailHref(w.id)} use:link>{w.name}</a>{#if part}<span class="tag">{part}</span>{/if}</td>
              <td class="v num">{#if hasStats(w)}{formatPercent(w.cpuPercent)}{:else}<span class="quiet">–</span>{/if}</td>
              <td class="v num">{#if hasStats(w)}{formatBytes(w.memBytes)}{:else}<span class="quiet">–</span>{/if}</td>
              <td class="acts">
                <a class="icon-btn" href="{detailHref(w.id)}?tab=console" use:link title="Console" aria-label="Console of {w.name}"><Icon name="terminal" /></a>
                <a class="icon-btn" href="{detailHref(w.id)}?tab=logs" use:link title="Logs" aria-label="Logs of {w.name}"><Icon name="logs" /></a>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </section>
  {/if}
</main>

<style>
  .addrs {
    display: grid;
    gap: 8px;
    margin: 0 0 24px;
    padding: 0;
    list-style: none;
  }
  .addrs li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
  }
  .c {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }
  .u {
    min-width: 0;
    color: var(--text-2);
    font-size: 15px;
    overflow-wrap: anywhere;
  }
  .u b {
    color: var(--text);
    font-size: 20px;
    font-weight: 600;
  }
  .off,
  .off b {
    color: var(--text-3);
    font-weight: 400;
  }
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
  }
  tbody tr:hover td {
    background: var(--surface-hover);
  }
  th:first-child,
  td:first-child {
    padding-left: 0;
  }
  .nm {
    display: inline-block;
    margin-right: 8px;
    padding: 4px 0;
    color: var(--text);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .nm:hover {
    color: var(--link);
  }
  th.v,
  .v {
    width: 88px;
    text-align: right;
    white-space: nowrap;
  }
  .acts {
    width: 1%;
    padding-right: 0;
    white-space: nowrap;
  }
  @media (max-width: 720px) {
    .do {
      width: 100%;
      margin-left: 0;
    }
    .c,
    .open {
      width: 100%;
      justify-content: space-between;
    }
    .open {
      justify-content: center;
    }
    thead {
      display: none;
    }
    tr {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto 56px auto;
      align-items: center;
      gap: 0 8px;
      border-bottom: 1px solid var(--box-head-border);
    }
    td {
      width: auto !important;
      padding: 0;
      border: 0;
    }
    .nm {
      padding: 12px 0;
    }
    .acts {
      margin-right: -12px;
    }
  }
</style>

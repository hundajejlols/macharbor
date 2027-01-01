<script>
  // A Compose project as one app.
  import AppAddress from '../components/AppAddress.svelte';
  import AppBackups from '../components/AppBackups.svelte';
  import AppDetails from '../components/AppDetails.svelte';
  import AppHeader from '../components/AppHeader.svelte';
  import AppHistory from '../components/AppHistory.svelte';
  import Icon from '../components/Icon.svelte';
  import DeviceNote from '../components/DeviceNote.svelte';
  import { deviceGone, splitRef } from '../lib/devices.js';
  import { buildApps, stateLabel } from '../lib/apps.js';
  import { hasStats } from '../lib/detail.js';
  import { watchDetails } from '../lib/details.svelte.js';
  import { formatBytes, formatPercent } from '../lib/format.js';
  import { allWorkloads, deviceOf, live } from '../lib/live.svelte.js';
  import { detailHref } from '../lib/match.js';
  import { link } from '../lib/router.svelte.js';

  let { name, ondelete } = $props();
  // name is "@<device>/<project>" for a project on a device.
  const where = $derived(splitRef(name));
  const app = $derived(buildApps(allWorkloads().filter((w) => w.kind === 'container' && (w.device || '') === where.device && w.composeProject === where.rest))[0]);
  const device = $derived(deviceOf(where));
  const gone = $derived(deviceGone(device));
  const details = watchDetails(() => app);
</script>

<main class="page">
  {#if !app}
    <div class="page-hd line"><h1>{where.rest}</h1></div>
    {#if device && !device.listed}
      <DeviceNote {device} />
    {:else if live.loaded}
      <p>There is no app with this name. It may have been deleted. <a href="/" use:link>Back to the overview</a></p>
    {:else}
      <p class="quiet" role="status">Loading…</p>
    {/if}
  {:else}
    <AppHeader {app} details={details.value} {ondelete} line />
    {#if device}<DeviceNote {device} />{/if}
    {#if !gone}<AppAddress {app} />{/if}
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
              <td><a class="nm" href={detailHref(w.id)} use:link>{w.name}</a>{#if part && !gone}<span class="tag">{part}</span>{/if}</td>
              <td class="v num">{#if hasStats(w) && !gone}{formatPercent(w.cpuPercent)}{:else}<span class="quiet">–</span>{/if}</td>
              <td class="v num">{#if hasStats(w) && !gone && w.memBytes !== null}{formatBytes(w.memBytes)}{:else}<span class="quiet">–</span>{/if}</td>
              <td class="acts">
                <a class="icon-btn" href="{detailHref(w.id)}?tab=console" use:link title="Console" aria-label="Console of {w.name}"><Icon name="terminal" /></a>
                <a class="icon-btn" href="{detailHref(w.id)}?tab=logs" use:link title="Logs" aria-label="Logs of {w.name}"><Icon name="logs" /></a>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </section>
    {#if !device}<AppBackups {app} />{/if}
    {#if !gone}<AppHistory {app} />{/if}
    <AppDetails {app} details={details.value} />
  {/if}
</main>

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

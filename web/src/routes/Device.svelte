<script>
  // A Linux device: its readings, apps and charts.
  import AppsTable from '../components/AppsTable.svelte';
  import DeviceDialogs from '../components/DeviceDialogs.svelte';
  import DeviceNote from '../components/DeviceNote.svelte';
  import HostHistory from '../components/HostHistory.svelte';
  import HostReadings from '../components/HostReadings.svelte';
  import Icon from '../components/Icon.svelte';
  import Menu from '../components/Menu.svelte';
  import { buildApps, filterApps } from '../lib/apps.js';
  import { deviceGone, deviceTag, when } from '../lib/devices.js';
  import { formatRunning } from '../lib/format.js';
  import { live } from '../lib/live.svelte.js';
  import { link } from '../lib/router.svelte.js';

  let { id, ondelete } = $props();
  let query = $state('');
  let dialog = $state(''); // '' | change | remove

  const d = $derived(live.devices.find((x) => x.id === id));
  const online = $derived(d?.link === 'online');
  const down = $derived(d?.engines.some((e) => !e.available)); // no Docker
  const stale = $derived(deviceGone(d));
  let opened = $state.raw(); // the device of the dialog, which may leave the list first
  const apps = $derived(buildApps(d?.workloads));
  const shown = $derived(filterApps(apps, query));
  const running = $derived(d?.host ? formatRunning(d.host.uptime) : '');

  function open(name) {
    opened = d;
    dialog = name;
  }
</script>

<main class="page">
  {#if !d}
    <div class="page-hd line"><h1>{live.loaded ? 'Not found' : 'Loading…'}</h1></div>
    {#if live.loaded}<p>This device is not in MacHarbor. <a href="/" use:link>Back to the overview</a></p>{/if}
  {:else}
    <div class="page-hd line">
      <h1>{d.name}</h1>
      {#if online}<span class="quiet">Linux device at {d.address}{running ? `, running for ${running}` : ''}</span>
      {:else if deviceTag(d)}<span class="tag">{deviceTag(d)}{d.link === 'offline' && d.since ? ` since ${when(d.since)}` : ''}</span><span class="quiet">{d.address}</span>{/if}
      <div class="do">
        <Menu class="icon-btn" label="More actions for {d.name}" title="More">
          {#snippet button()}<Icon name="more" />{/snippet}
          <button type="button" onclick={() => open('change')}><Icon name="gear" />Change name or address</button>
          <button class="del" type="button" onclick={() => open('remove')}><Icon name="trash" />Remove device</button>
        </Menu>
      </div>
    </div>
    <DeviceNote device={d} />
    <HostReadings host={d.host} off={!online} />

    <section class="apps">
      <div class="sec-hd">
        <h2>{stale && d.listed ? `Apps as of ${when(d.listed)}` : 'Apps'}</h2>
        {#if apps.length && !stale}<input class="input" type="search" placeholder="Filter" aria-label="Filter apps" autocomplete="off" bind:value={query} />{/if}
      </div>
      {#if !d.listed}
        <p class="quiet">{online && !down ? 'Loading the apps…' : `The apps are shown here when ${d.name} answers.`}</p>
      {:else if !apps.length}
        <div class="empty">
          <h3>No apps yet</h3>
          {#if !stale}
            <p>Create the first one from a Docker image. It runs on {d.name}, also when this Mac is off.</p>
            <div class="ways">
              <a class="btn btn-primary" href="/new/container?on={d.id}" use:link>New container</a>
              <a class="btn" href="/new/compose?on={d.id}" use:link>Compose project</a>
            </div>
          {/if}
        </div>
      {:else if !shown.length}
        <p role="status">No app matches “{query}”. <button class="btn btn-ghost" type="button" onclick={() => (query = '')}>Clear filter</button></p>
      {:else}
        <AppsTable apps={shown} {ondelete} {stale} />
      {/if}
    </section>

    {#if online}
      <HostHistory host={d.host} target="@{d.id}/host" />
    {:else}
      <section class="sec">
        <div class="sec-hd"><h2>History</h2></div>
        <p class="nochart">The history is stored on {d.name}. It shows again when the device is online.</p>
      </section>
    {/if}
  {/if}
  {#if dialog}<DeviceDialogs device={d ?? opened} mode={dialog} onclose={() => (dialog = '')} />{/if}
</main>

<style>
  .sec-hd .input {
    width: 200px;
  }
  .empty {
    max-width: 60ch;
    padding: 16px 0;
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
  .nochart {
    display: grid;
    place-items: center;
    min-height: 150px;
    padding: 16px;
    border-block: 1px solid var(--border);
    color: var(--text-3);
    text-align: center;
  }
  @media (max-width: 720px) {
    .apps .sec-hd {
      flex-wrap: wrap;
    }
    .apps .sec-hd .input {
      order: 3;
      width: 100%;
    }
  }
</style>

<script>
  // The left list: the Mac, then every container and machine on its own line.
  // With Linux devices each of them is a heading with its own list.
  import Icon from './Icon.svelte';
  import { deviceGone, deviceHref, deviceTag } from '../lib/devices.js';
  import { live } from '../lib/live.svelte.js';
  import { engineDown } from '../lib/overview.js';
  import { link, router } from '../lib/router.svelte.js';
  import { listRows } from '../lib/tree.js';

  // onpick runs when a link is activated (App closes the drawer).
  let { onpick } = $props();

  const rows = $derived(listRows(live.workloads, router.route));
  const empty = $derived(live.engines.some((e) => !e.available) ? engineDown(live.engines).title : 'Nothing here yet');
  const hostname = $derived(live.host?.hostname || 'Mac');
  const onMac = $derived(router.route.name === 'overview' ? 'page' : undefined);
  const places = $derived([
    { id: '', name: hostname, icon: 'server', href: '/', tag: '', current: onMac, rows, empty: live.loaded ? empty : 'Loading…' },
    ...live.devices.map((d) => ({
      id: d.id,
      name: d.name,
      icon: 'board',
      href: deviceHref(d.id),
      tag: deviceTag(d),
      gone: deviceGone(d),
      current: router.route.name === 'device' && router.route.params.id === d.id ? 'page' : undefined,
      rows: listRows(d.workloads, router.route),
      empty: d.link === 'connecting' ? 'Connecting…' : d.listed ? 'Nothing here yet' : '',
    })),
  ]);
  let folded = $state({});
</script>

{#snippet list(rows, gone)}
  {#each rows as r (r.id)}
    <li>
      <a class="row" class:off={gone || r.note === 'Stopped'} class:on={r.on && !gone} href={r.href} use:link onclick={onpick} aria-current={r.current} title="{r.name}: {r.about}">
        <span class="k"><Icon name={r.icon} /></span>
        {#if r.vmid}<span class="id">{r.vmid}</span>{/if}
        <span class="name">{r.name}</span>
        <span class="sr-only">{r.about}{gone ? ', last known' : ''}</span>
        {#if r.note && !gone}<small aria-hidden="true">{r.note}</small>{/if}
      </a>
    </li>
  {/each}
{/snippet}

{#if live.devices.length}
  {#each places as p, i (p.id)}
    <div class="dev" class:sel={p.current}>
      <button class="fold" type="button" aria-expanded={!folded[p.id]} aria-controls="list-{p.id}" aria-label="Apps of {p.name}" onclick={() => (folded[p.id] = !folded[p.id])}><Icon name="right" size={14} /></button>
      <a id={i === 0 ? 'list-first' : undefined} href={p.href} use:link onclick={onpick} aria-current={p.current} title={p.name}>
        <Icon name={p.icon} /><span class="name">{p.name}</span>{#if p.tag}<small class="warn">{p.tag}</small>{/if}
      </a>
    </div>
    <div class="in" id="list-{p.id}" hidden={folded[p.id]}>
      {#if p.rows.length}<ul>{@render list(p.rows, p.gone)}</ul>{:else if p.empty}<p>{p.empty}</p>{/if}
    </div>
  {/each}
{:else}
  <a id="list-first" class="row mac" href="/" use:link onclick={onpick} aria-current={onMac} title={hostname}>
    <span class="k"><Icon name="server" /></span>
    <span class="name">{hostname}</span>
  </a>
  {#if !live.loaded}
    <p role="status">Loading…</p>
  {:else if rows.length}
    <ul>{@render list(rows, false)}</ul>
  {:else}
    <p>{empty}</p>
  {/if}
{/if}
{#if live.loaded}
  <a class="add" href="/new/device" use:link onclick={onpick} aria-current={router.route.name === 'add-device' ? 'page' : undefined}><Icon name="plus" />Add device</a>
{/if}

<style>
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 28px;
    padding: 0 12px;
    color: var(--text);
  }
  .row:hover {
    background: var(--surface-hover);
    text-decoration: none;
  }
  .row:focus-visible {
    outline-offset: -2px;
  }
  .mac {
    min-height: 32px;
    font-weight: 600;
  }
  /* Hairline between the Mac and the list */
  .mac + :global(*) {
    margin-top: 8px;
    padding-top: 8px;
    border-top: 1px solid var(--box-head-border);
  }
  .k {
    position: relative;
    flex: none;
    width: 16px;
    height: 16px;
    color: var(--text-2);
  }
  .on .k::after {
    content: '';
    position: absolute;
    right: -3px;
    bottom: -3px;
    box-sizing: border-box;
    width: 8px;
    height: 8px;
    border: 1.5px solid var(--surface);
    border-radius: 50%;
    background: var(--state-running);
  }
  .id {
    flex: none;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  small {
    flex: none;
    color: var(--text-3);
    font-size: 12px;
    font-weight: 400;
  }
  .off,
  .off .k {
    color: var(--text-3);
  }
  .row[aria-current] {
    background: var(--selected);
    color: var(--selected-text);
    font-weight: 600;
  }
  .row[aria-current] :is(.k, .id, small) {
    color: inherit;
  }
  .row[aria-current].on .k::after {
    border-color: var(--selected);
  }
  p {
    padding-inline: 12px;
    color: var(--text-3);
  }
  .dev {
    display: flex;
    align-items: center;
  }
  .in {
    margin-bottom: 8px;
  }
  .in .row,
  .in p {
    padding-left: 32px;
  }
  .in p {
    padding-block: 4px;
  }
  .fold {
    flex: none;
    display: grid;
    place-items: center;
    width: 24px;
    height: 28px;
    margin-left: 4px;
    padding: 0;
    border: 0;
    background: none;
    color: var(--text-3);
    cursor: pointer;
  }
  .fold[aria-expanded='true'] :global(.icon) {
    transform: rotate(90deg);
  }
  .dev a {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    padding: 0 12px 0 4px;
    color: var(--text);
    font-weight: 600;
  }
  .dev a:hover {
    background: var(--surface-hover);
    text-decoration: none;
  }
  .dev a:focus-visible,
  .fold:focus-visible,
  .add:focus-visible {
    outline-offset: -2px;
  }
  .dev .warn {
    color: var(--warn);
    font-weight: 600;
  }
  .sel {
    background: var(--selected);
  }
  .sel :is(a, .fold) {
    color: var(--selected-text);
  }
  .sel a:hover {
    background: none;
  }
  .add {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    margin-top: 8px;
    padding: 0 12px;
    border-top: 1px solid var(--box-head-border);
  }
  .add[aria-current] {
    background: var(--selected);
    color: var(--selected-text);
  }
  @media (max-width: 900px) {
    .dev a,
    .add {
      min-height: 44px;
    }
    .fold {
      width: 40px;
      height: 44px;
      margin: 0;
    }
    .add {
      padding-inline: 16px;
    }
    .row {
      min-height: 44px;
      padding: 0 16px;
    }
    p {
      padding-inline: 16px;
    }
    .in .row,
    .in p {
      padding-left: 40px;
    }
  }
</style>

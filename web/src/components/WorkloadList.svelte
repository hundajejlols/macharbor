<script>
  // The left list: the Mac, then every container and machine on its own line.
  import Icon from './Icon.svelte';
  import { live } from '../lib/live.svelte.js';
  import { engineDown } from '../lib/overview.js';
  import { link, router } from '../lib/router.svelte.js';
  import { listRows } from '../lib/tree.js';

  // onpick runs when a link is activated (App closes the drawer).
  let { onpick } = $props();

  const rows = $derived(listRows(live.workloads, router.route));
  const empty = $derived(live.engines.some((e) => !e.available) ? engineDown(live.engines).title : 'Nothing here yet');
  const hostname = $derived(live.host?.hostname || 'Mac');
</script>

<a id="list-first" class="row mac" href="/" use:link onclick={onpick} aria-current={router.route.name === 'overview' ? 'page' : undefined} title={hostname}>
  <span class="k"><Icon name="server" /></span>
  <span class="name">{hostname}</span>
</a>
{#if !live.loaded}
  <p role="status">Loading…</p>
{:else if rows.length}
  <ul>
    {#each rows as r (r.id)}
      <li>
        <a class="row" class:off={r.note === 'Stopped'} class:on={r.on} href={r.href} use:link onclick={onpick} aria-current={r.current} title="{r.name}: {r.about}">
          <span class="k"><Icon name={r.icon} /></span>
          {#if r.vmid}<span class="id">{r.vmid}</span>{/if}
          <span class="name">{r.name}</span>
          <span class="sr-only">{r.about}</span>
          {#if r.note}<small aria-hidden="true">{r.note}</small>{/if}
        </a>
      </li>
    {/each}
  </ul>
{:else}
  <p>{empty}</p>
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
  @media (max-width: 900px) {
    .row {
      min-height: 44px;
      padding: 0 16px;
    }
    p {
      padding-inline: 16px;
    }
  }
</style>

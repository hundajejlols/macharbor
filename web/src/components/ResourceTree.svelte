<script>
  import StateBadge from './StateBadge.svelte';
  import { live } from '../lib/live.svelte.js';
  import { link, router } from '../lib/router.svelte.js';
  import { buildTree, workloadLabel } from '../lib/tree.js';

  // onpick runs when a tree link is activated (App closes the drawer).
  let { onpick } = $props();

  let query = $state('');
  const tree = $derived(buildTree(live.workloads, query));
  const route = $derived(router.route);
  const nodeCurrent = $derived(route.name === 'overview');
  const hostname = $derived(live.host?.hostname || 'Node');
</script>

<div class="filter">
  <label for="tree-filter" class="sr-only">Search the object tree</label>
  <input
    id="tree-filter"
    class="input"
    type="search"
    placeholder="Search…"
    autocomplete="off"
    spellcheck="false"
    bind:value={query}
  />
</div>

<ul class="rt">
  <li>
    <div class="row l0">
      <span class="caret" aria-hidden="true">▾</span>
      <span class="ico dc" aria-hidden="true"></span>
      <span class="name">Datacenter</span>
    </div>
    <ul>
      <li>
        <a
          class="row l1"
          href="/"
          use:link
          onclick={onpick}
          aria-current={nodeCurrent ? 'page' : undefined}
          title={hostname}
        >
          <span class="caret" aria-hidden="true">▾</span>
          <span class="ico node" aria-hidden="true"></span>
          <span class="name">{hostname}</span>
        </a>
        {#if !live.loaded}
          <p class="note" role="status">Loading…</p>
        {:else if live.workloads.length === 0}
          <p class="note">No objects</p>
        {:else if tree.kinds.length === 0}
          <p class="note" role="status">No results</p>
        {:else}
          <ul>
            {#each tree.kinds as g (g.kind)}
              <li>
                <span class="grp" id="tree-grp-{g.kind}">{g.label}</span>
                <ul aria-labelledby="tree-grp-{g.kind}">
                  {#each g.items as item (item.id)}
                    <li>
                      <a
                        class="row leaf"
                        class:off={item.state === 'stopped'}
                        href={item.href}
                        use:link
                        onclick={onpick}
                        aria-current={route.name === 'detail' && route.params.id === item.id ? 'page' : undefined}
                        title={workloadLabel(item)}
                      >
                        <span class="ico {g.kind}" aria-hidden="true"></span>
                        <span class="name">{#if item.vmid}<span class="vmid">{item.vmid}</span> ({item.name}){:else}{item.name}{/if}</span>
                        <StateBadge state={item.state} compact />
                      </a>
                    </li>
                  {/each}
                </ul>
              </li>
            {/each}
          </ul>
        {/if}
      </li>
    </ul>
  </li>
</ul>

<style>
  .filter {
    padding: 0 8px 6px;
  }
  .filter .input {
    min-height: 1.75rem;
    padding: 0.2rem 0.5rem;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 1.6rem;
    padding: 3px 8px 3px 0;
    color: var(--text);
    white-space: nowrap;
  }
  a.row {
    text-decoration: none;
  }
  a.row:hover {
    background: var(--surface-hover);
    text-decoration: none;
  }
  a.row:focus-visible {
    outline-offset: -2px;
  }
  a.row[aria-current='page'] {
    background: var(--selected);
    color: var(--selected-text);
  }
  .l0 {
    padding-left: 8px;
    font-weight: 600;
  }
  .l1 {
    padding-left: 20px;
    font-weight: 600;
    margin-top: 4px;
  }
  .leaf {
    padding-left: 44px;
  }
  .leaf.off:not([aria-current='page']) {
    color: var(--text-3);
  }
  .name {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .vmid {
    font-variant-numeric: tabular-nums;
    color: var(--text-2);
  }
  a.row[aria-current='page'] .vmid,
  .leaf.off:not([aria-current='page']) .vmid {
    color: inherit;
  }
  .grp {
    display: block;
    margin-top: 6px;
    padding: 3px 8px 3px 44px;
    color: var(--text-3);
    font-size: var(--fs-xs);
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .note {
    padding: 3px 8px 3px 44px;
    color: var(--text-3);
  }
  .caret {
    width: 10px;
    color: var(--text-3);
    font-size: 10px;
    flex: none;
  }
  .ico {
    width: 14px;
    height: 14px;
    border-radius: 3px;
    flex: none;
    background: var(--ico-other);
  }
  .ico.dc {
    background: var(--ico-dc);
  }
  .ico.node {
    background: var(--ico-node);
    border-radius: 4px;
  }
  .ico.container {
    background: var(--ico-container);
  }
  .ico.machine {
    background: var(--ico-machine);
  }
  .ico.vm {
    background: var(--ico-vm);
  }
</style>

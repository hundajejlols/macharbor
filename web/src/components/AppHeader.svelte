<script>
  // The heading of the page of an app: its name, how it is, and its actions.
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';
  import { appCanRun, stateLabel } from '../lib/apps.js';
  import { canBackUp } from '../lib/backups.js';
  import { openBackup } from '../lib/backups.svelte.js';
  import { formatRunning } from '../lib/format.js';
  import { live } from '../lib/live.svelte.js';
  import { ACTIONS, pending, runAppAction } from '../lib/workload-actions.svelte.js';

  // line: a line under the heading, for a page without tabs.
  let { app, details, ondelete, line = false, children } = $props();
  const label = $derived(stateLabel(app));
  const busy = $derived(pending[app.id]);
  const since = $derived.by(() => {
    live.workloads; // counts on with every update
    return details?.startedAt ? formatRunning(Math.max(0, (Date.now() - new Date(details.startedAt)) / 1000)) : '';
  });
</script>

<div class="page-hd" class:line>
  <h1>{app.name}</h1>
  {#if label}<span class="tag">{label}</span>{:else}<span class="quiet">running{since ? ` for ${since}` : ''}</span>{/if}
  {@render children?.()}
  <div class="do">
    {#each ['start', 'stop', 'restart'].filter((a) => appCanRun(app, a)) as a (a)}
      <button class="btn" type="button" disabled={!!busy} onclick={() => runAppAction(app, a)}
        >{#if busy === a}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name={a === 'start' ? 'play' : a} size={14} />{/if}{ACTIONS[a].label}</button
      >
    {/each}
    <Menu class="icon-btn" label="More actions" title="More">
      {#snippet button()}<Icon name="more" />{/snippet}
      {#if canBackUp(app.items[0])}<button type="button" disabled={!!busy} onclick={() => openBackup(app.items[0])}><Icon name="archive" />Back up now</button>{/if}
      <button class="del" type="button" disabled={!!busy} onclick={() => ondelete(app.kind === 'compose' ? app : app.items[0])}><Icon name="trash" />Delete</button>
    </Menu>
    {#if busy}<span class="sr-only" role="status">{ACTIONS[busy].label}: in progress</span>{/if}
  </div>
</div>

<style>
  @media (max-width: 720px) {
    .do {
      width: 100%;
      margin-left: 0;
    }
  }
</style>

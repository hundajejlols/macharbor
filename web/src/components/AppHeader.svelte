<script>
  // The heading of the page of an app: its name, how it is, and its actions.
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';
  import { appCanRun, stateLabel } from '../lib/apps.js';
  import { deviceGone, deviceTag } from '../lib/devices.js';
  import { canBackUp } from '../lib/backups.js';
  import { openBackup } from '../lib/backups.svelte.js';
  import { formatRunning } from '../lib/format.js';
  import { deviceOf, live, placeName } from '../lib/live.svelte.js';
  import { ACTIONS, pending, runAppAction } from '../lib/workload-actions.svelte.js';

  // line: a line under the heading, for a page without tabs.
  let { app, details, ondelete, line = false, children } = $props();
  const device = $derived(deviceOf(app));
  const gone = $derived(deviceGone(device));
  const label = $derived(stateLabel(app));
  const busy = $derived(pending[app.id]);
  const since = $derived.by(() => {
    live.workloads, live.devices; // counts on with every update
    return details?.startedAt ? formatRunning(Math.max(0, (Date.now() - new Date(details.startedAt)) / 1000)) : '';
  });
</script>

<div class="page-hd" class:line>
  <h1>{app.name}</h1>
  {#if placeName(app)}<span class="place"><Icon name={device ? 'board' : 'server'} size={14} /><span>on {placeName(app)}</span></span>{/if}
  {#if gone}<span class="tag">{deviceTag(device) || 'Connecting'}</span>{:else if label}<span class="tag">{label}</span>{:else}<span class="quiet">running{since ? ` for ${since}` : ''}</span>{/if}
  {@render children?.()}
  {#if !gone}<div class="do">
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
  </div>{/if}
</div>

<style>
  .place {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    max-width: 100%;
    padding: 0 8px;
    border: 1px solid var(--border-strong);
    border-radius: 3px;
    font-size: 13px;
    font-weight: 600;
    line-height: 22px;
  }
  .place span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .place :global(.icon) {
    color: var(--text-2);
  }
  @media (max-width: 720px) {
    .do {
      width: 100%;
      margin-left: 0;
    }
  }
</style>

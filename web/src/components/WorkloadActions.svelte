<script>
  import Icon from './Icon.svelte';
  import { canBackUp } from '../lib/backups.js';
  import { openBackup } from '../lib/backups.svelte.js';
  import { ACTIONS, canRun, pending, runAction } from '../lib/workload-actions.svelte.js';

  let { workload, ondelete, labels = false } = $props();
  const busy = $derived(pending[workload.id]);
  const icons = { start: 'play', stop: 'stop', restart: 'restart' };
</script>

<div class="actions" role="group" aria-label="Actions: {workload.name}">
  {#each ['start', 'stop', 'restart'] as a (a)}
    <button
      class={labels ? 'btn' : 'icon-btn'}
      type="button"
      title={ACTIONS[a].label}
      aria-label={labels ? undefined : `${ACTIONS[a].label} ${workload.name}`}
      disabled={!!busy || !canRun(workload, a)}
      onclick={() => runAction(workload, a)}
    >
      {#if busy === a}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name={icons[a]} size={labels ? 14 : 16} />{/if}
      {#if labels}{ACTIONS[a].label}{/if}
    </button>
  {/each}
  {#if canBackUp(workload)}
    <button
      class={labels ? 'btn' : 'icon-btn'}
      type="button"
      title="Back up now"
      aria-label={labels ? undefined : `Back up ${workload.name}`}
      disabled={!!busy}
      onclick={() => openBackup(workload)}
    >
      <Icon name="archive" size={labels ? 14 : 16} />
      {#if labels}Back up now{/if}
    </button>
  {/if}
  <button
    class={labels ? 'btn danger-outline' : 'icon-btn danger'}
    type="button"
    title="Delete"
    aria-label={labels ? undefined : `Delete ${workload.name}`}
    disabled={!!busy}
    onclick={() => ondelete(workload)}
  >
    <Icon name="trash" size={labels ? 14 : 16} />
    {#if labels}Delete{/if}
  </button>
  {#if busy}<span class="sr-only" role="status">{ACTIONS[busy].label}: in progress</span>{/if}
</div>

<style>
  .actions {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 0.15rem;
    justify-content: flex-end;
  }
  /* Labelled buttons (object header): compact, like the classic toolbar. */
  .actions:has(:global(.btn)) {
    gap: 6px;
  }
  .actions :global(.btn) {
    min-height: 1.85rem;
    padding: 0 0.7rem;
    font-size: 12.5px;
  }
  @media (max-width: 720px) {
    .actions {
      justify-content: flex-start;
    }
    .actions :global(.btn) {
      min-height: 44px;
    }
  }
  /* "Delete" stands apart and is red. */
  .danger-outline {
    margin-left: 6px;
    color: var(--danger);
  }
  .danger-outline:hover:not(:disabled) {
    background: var(--danger-soft);
    border-color: var(--danger);
  }
</style>

<script>
  // The running or the last backup or restore.
  import { api } from '../lib/api.js';
  import { finishedNotice, jobPercent, jobTitle } from '../lib/backups.js';
  import { backups, loadBackups } from '../lib/backups.svelte.js';
  import { formatBytes, formatPair } from '../lib/format.js';

  let { job } = $props();
  let canceling = $state(false);
  let error = $state('');
  const running = $derived(job.state === 'running');
  const percent = $derived(jobPercent(job));
  const outcome = $derived(running ? null : finishedNotice({ ...job, state: 'running' }, job));

  async function cancel() {
    canceling = true;
    error = '';
    try {
      await api.cancelBackup();
    } catch (e) {
      error = e.message;
      canceling = false;
    }
    loadBackups();
  }
</script>

<div class="job">
  {#if running}
    <div class="top">
      <strong role="status">{jobTitle(job)}</strong>
      {#if job.canCancel}
        <button class="btn sm" type="button" onclick={cancel} disabled={canceling}>{canceling ? 'Canceling…' : 'Cancel'}</button>
      {/if}
    </div>
    <div
      class="bar"
      class:unknown={percent === null}
      role="progressbar"
      aria-label={jobTitle(job)}
      aria-valuemin="0"
      aria-valuemax="100"
      aria-valuenow={percent ?? undefined}
    >
      <i style:width="{percent ?? 100}%"></i>
    </div>
    <p class="step">
      <span class="what">{job.step}</span>
      {#if job.total > 0}<span class="num">{formatPair(Math.min(job.done, job.total), job.total)}</span>{:else if job.done > 0}<span class="num">{formatBytes(job.done)}</span>{/if}
    </p>
    {#if error}<p class="alert" role="alert">{error}</p>{/if}
    {#if backups.error}<p class="alert" role="alert">{backups.error}. Trying again…</p>{/if}
  {:else}
    {#if outcome.kind === 'error'}<p class="alert" role="alert">{outcome.text}</p>{:else}<p role="status">{outcome.text}</p>{/if}
    {#if job.notes.length}
      <ul>
        {#each job.notes as n, i (i)}<li>{n}</li>{/each}
      </ul>
    {/if}
  {/if}
</div>

<style>
  .job {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-2);
    font-size: 12.5px;
    overflow-wrap: anywhere;
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--sp-3);
    min-height: 1.7rem;
  }
  .sm {
    min-height: 1.7rem;
    padding: 0 0.6rem;
    font-size: 12px;
  }
  .bar {
    height: 12px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .bar.unknown i {
    opacity: 0.35;
    animation: pulse 1.6s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.8;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .bar.unknown i {
      animation: none;
    }
  }
  .step {
    display: flex;
    justify-content: space-between;
    gap: var(--sp-3);
    color: var(--text-2);
  }
  .what {
    min-width: 0;
  }
  .step .num {
    flex: none;
  }
  ul {
    margin: 0;
    padding-left: 1.2rem;
    color: var(--text-2);
  }
</style>

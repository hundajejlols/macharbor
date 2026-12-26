<script>
  // What a backup of the object contains, the user's choice of folders, and
  // then the progress. It goes on when the dialog is closed.
  import { untrack } from 'svelte';
  import { api } from '../lib/api.js';
  import { BACKUP_KIND, defaultInclude, isVM, planBytes } from '../lib/backups.js';
  import { backups, loadBackups } from '../lib/backups.svelte.js';
  import { formatBytes } from '../lib/format.js';
  import BackupJob from './BackupJob.svelte';
  import Dialog from './Dialog.svelte';

  let { workload, onclose } = $props();
  let plan = $state(null);
  let include = $state([]);
  let error = $state('');
  let starting = $state(false);
  let started = $state(false);

  const total = $derived(plan ? planBytes(plan, include) : null);
  const list = $derived(backups.list);
  const running = $derived(list?.job?.state === 'running');
  const size = (f) => (f.known ? formatBytes(f.bytes) : `more than ${formatBytes(f.bytes)}`);
  const tooBig = $derived(!!list?.available && !!total && total.bytes > list.freeBytes);

  $effect(() => {
    const id = workload.id;
    untrack(async () => {
      loadBackups();
      try {
        plan = await api.backupPlan(id);
        include = defaultInclude(plan);
      } catch (e) {
        error = e.message;
      }
    });
    return () => (backups.attended = false);
  });

  // A backup that went well needs no more reading; problems stay on screen.
  $effect(() => {
    if (!started || running) return;
    const job = list?.job;
    if (job && job.state !== 'failed' && !job.notes.length) onclose();
  });

  async function start(e) {
    e.preventDefault();
    if (starting || !plan) return;
    starting = true;
    error = '';
    try {
      await api.startBackup(workload.id, include);
      backups.attended = true;
      await loadBackups();
      started = true;
    } catch (err) {
      error = err.message;
    } finally {
      starting = false;
    }
  }
</script>

<Dialog title="Back up {plan ? `${BACKUP_KIND[plan.kind]} “${plan.name}”` : `“${workload.composeProject || workload.name}”`}" {onclose}>
  {#if started && list?.job}
    <BackupJob job={list.job} />
    {#if running}<p class="muted">You can close this window: the backup goes on, and the Backups tab shows its progress.</p>{/if}
  {:else if running && !starting}
    <p>Another backup or restore is running. Wait until it ends.</p>
    <BackupJob job={list.job} />
  {:else}
    {#if plan}
      <form id="backup-form" onsubmit={start}>
        {#if plan.kind === 'compose'}
          <p class="muted">The whole project: {plan.containers.join(', ')}.</p>
        {/if}
        <fieldset disabled={starting}>
          <legend class="sr-only">What to back up</legend>
          <label class="row">
            <input type="checkbox" checked disabled />
            <span class="what">{plan.kind === 'machine' ? 'The whole machine' : isVM(plan.kind) ? 'The whole virtual machine' : 'Settings and app data'}</span>
            <span class="num">{plan.appBytes > 0 ? formatBytes(plan.appBytes) : ''}</span>
          </label>
          {#each plan.folders as f (f.path)}
            <label class="row">
              <input type="checkbox" value={f.path} bind:group={include} disabled={!!f.reason} />
              <span class="what">
                <span class="mono">{f.path}</span>
                {#if f.reason}<small>{f.reason}</small>{:else if f.volume}<small>volume on another disk or computer</small>{/if}
              </span>
              <span class="num">{f.reason ? '' : size(f)}</span>
            </label>
          {/each}
        </fieldset>
        {#if list?.available}
          <p class="muted">
            To <span class="mono">{list.folder}</span>, {formatBytes(list.freeBytes)} free.
            {#if plan.kind !== 'machine' && !isVM(plan.kind)}Up to {total.atLeast ? 'more than ' : ''}{formatBytes(total.bytes)} before compression.{/if}
          </p>
        {/if}
        {#if plan.running}
          <p class="muted">
            {#if plan.kind === 'machine'}The machine may pause for a moment.
            {:else if isVM(plan.kind)}The VM shuts down, is copied in a moment, and starts again while the copy is compressed.
            {:else}{plan.kind === 'compose' ? 'The project' : 'The container'} stops while
              its data is copied, and starts again by itself.{/if}
          </p>
        {/if}
        {#if tooBig}<p class="banner">This may not fit in the backup folder.</p>{/if}
        {#if list && !list.available}<p class="alert" role="alert">{list.error}</p>{/if}
      </form>
    {:else if !error}
      <p class="wait" role="status"><span class="spinner" aria-hidden="true"></span>Looking at the data…</p>
    {/if}
    {#if error}<p class="alert" role="alert"><strong>Could not back up:</strong> {error}</p>{/if}
  {/if}
  {#snippet buttons()}
    <button class="btn" type="button" onclick={onclose}>{started || running ? 'Close' : 'Cancel'}</button>
    {#if !started && !(running && !starting)}
      <button class="btn btn-primary" type="submit" form="backup-form" disabled={!plan || starting || (!!list && !list.available)}>
        {#if starting}<span class="spinner" aria-hidden="true"></span>{/if}Back up now
      </button>
    {/if}
  {/snippet}
</Dialog>

<style>
  form {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-3);
  }
  fieldset {
    min-width: 0;
    max-height: 45vh;
    overflow: auto;
    margin: 0;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .row {
    display: flex;
    align-items: flex-start;
    gap: var(--sp-2);
    padding: 7px 10px;
    cursor: pointer;
  }
  .row:has(input:disabled) {
    cursor: default;
  }
  .row + .row {
    border-top: 1px solid var(--box-head-border);
  }
  .row input {
    flex: none;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .what {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  small {
    display: block;
    font-size: 12px;
    color: var(--text-3);
  }
  .row .num {
    flex: none;
    color: var(--text-2);
  }
  .muted {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .wait {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
  }
</style>

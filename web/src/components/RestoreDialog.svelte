<script>
  // Restore as a copy, or in place of the current object after typing its name.
  import { api } from '../lib/api.js';
  import { BACKUP_KIND, exists, isVM } from '../lib/backups.js';
  import { backups, loadBackups } from '../lib/backups.svelte.js';
  import { live } from '../lib/live.svelte.js';
  import BackupJob from './BackupJob.svelte';
  import Dialog from './Dialog.svelte';

  let { backup, onclose } = $props();
  let mode = $state('copy');
  let typed = $state('');
  let error = $state('');
  let starting = $state(false);
  let started = $state(false);

  const current = $derived(exists(backup, live.workloads));
  const replacing = $derived(mode === 'replace' && current);
  const ready = $derived(!replacing || typed === backup.name);
  const job = $derived(backups.list?.job);
  const running = $derived(job?.state === 'running');
  const machine = $derived(backup.kind === 'machine');
  const vm = $derived(isVM(backup.kind));
  const when = $derived(new Date(backup.created).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' }));

  $effect(() => () => (backups.attended = false));

  $effect(() => {
    if (started && job && !running && job.state !== 'failed' && !job.notes.length) onclose();
  });

  async function start(e) {
    e.preventDefault();
    if (starting || !ready) return;
    starting = true;
    error = '';
    try {
      await api.restoreBackup(backup.id, mode);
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

<Dialog title="Restore {BACKUP_KIND[backup.kind]} “{backup.name}”" danger={replacing && !started} {onclose}>
  {#if started && job}
    <BackupJob {job} />
    {#if running}<p class="muted">You can close this window: the restore goes on, and the Backups tab shows its progress.</p>{/if}
  {:else}
    <form id="restore-form" onsubmit={start}>
      <p class="muted">The state from {when}.</p>
      <fieldset disabled={starting}>
        <legend class="sr-only">How to restore</legend>
        <label class="opt">
          <input type="radio" name="mode" value="copy" bind:group={mode} />
          <span>
            <strong>As a copy</strong>
            <small>
              {#if machine}A new machine next to the current one. It is not started.
              {:else if vm}A new virtual machine next to the current one, with its own network address. It is not started. Inside, it is the
                same system: name, accounts and keys. Change them if both run.
              {:else}New containers and folders next to the current ones. Nothing is started: the copy uses the same ports, so stop the
                original before you start it.{/if}
            </small>
          </span>
        </label>
        <label class="opt">
          <input type="radio" name="mode" value="replace" bind:group={mode} />
          <span>
            <strong>{current ? 'Replace the current one' : 'Under its own name'}</strong>
            <small>
              {#if current}Everything changed since then goes away. The current state is backed up first, so you can go back.
              {:else}“{backup.name}” no longer exists; it is created again{machine || vm ? '' : ' with its data in the original places'}.{/if}
            </small>
          </span>
        </label>
      </fieldset>
      {#if backup.skipped.length}
        <div class="muted">
          Not in this backup:
          <ul>
            {#each backup.skipped as p (p)}<li class="mono">{p}</li>{/each}
          </ul>
          {vm ? 'It is attached again if it is still on this Mac.' : mode === 'copy' ? 'The copy uses the current ones, so changes there affect both.' : 'They stay as they are.'}
        </div>
      {/if}
      {#if replacing}
        <div class="field">
          <label for="restore-name">Type <strong class="mono">{backup.name}</strong> to confirm</label>
          <input id="restore-name" class="input mono" bind:value={typed} autocomplete="off" autocapitalize="off" spellcheck="false" disabled={starting} />
        </div>
      {/if}
      {#if error}<p class="alert" role="alert"><strong>Could not restore:</strong> {error}</p>{/if}
    </form>
  {/if}
  {#snippet buttons()}
    <button class="btn" type="button" onclick={onclose}>{started ? 'Close' : 'Cancel'}</button>
    {#if !started}
      <button class="btn {replacing ? 'btn-danger' : 'btn-primary'}" type="submit" form="restore-form" disabled={!ready || starting}>
        {#if starting}<span class="spinner" aria-hidden="true"></span>{/if}{replacing ? 'Replace' : 'Restore'}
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
    display: grid;
    gap: var(--sp-2);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }
  .opt {
    display: flex;
    gap: var(--sp-3);
    align-items: flex-start;
    padding: var(--sp-3);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    cursor: pointer;
  }
  .opt:has(input:checked) {
    border-color: var(--accent);
  }
  .opt input {
    flex: none;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .opt span {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  small {
    display: block;
    margin-top: 2px;
    font-size: 12px;
    color: var(--text-2);
  }
  .muted {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  ul {
    margin: 4px 0;
    padding-left: 1.2rem;
  }
  .field label {
    font-weight: 400;
    overflow-wrap: anywhere;
  }
</style>

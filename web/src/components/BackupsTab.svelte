<script>
  // The Backups tab: the folder, the running or last job, and the backups.
  import { untrack } from 'svelte';
  import { api } from '../lib/api.js';
  import { BACKUP_KIND, isVM, TRIGGER_LABEL } from '../lib/backups.js';
  import { backups, loadBackups, setBackupFolder } from '../lib/backups.svelte.js';
  import { formatBytes } from '../lib/format.js';
  import { notify } from '../lib/notices.svelte.js';
  import AutoBackups from './AutoBackups.svelte';
  import BackupJob from './BackupJob.svelte';
  import Box from './Box.svelte';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import RestoreDialog from './RestoreDialog.svelte';

  let editing = $state(false);
  let folder = $state('');
  let saving = $state(false);
  let folderError = $state('');
  let restoring = $state(null);
  let deleting = $state(null);
  let removing = $state(false);
  let deleteError = $state('');

  const list = $derived(backups.list);
  const running = $derived(list?.job?.state === 'running');
  const used = $derived((list?.backups ?? []).reduce((sum, b) => sum + b.bytes, 0));
  const date = (s) => new Date(s).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' });

  // A daily run may start while the page is open.
  $effect(() => {
    untrack(loadBackups);
    const timer = setInterval(loadBackups, 15000);
    return () => clearInterval(timer);
  });

  function edit() {
    folder = list.folder;
    folderError = '';
    editing = true;
  }

  async function save(e) {
    e.preventDefault();
    if (saving) return;
    saving = true;
    folderError = '';
    try {
      await setBackupFolder(folder.trim());
      editing = false;
      notify('Backup folder changed', 'success');
    } catch (err) {
      folderError = err.message;
    } finally {
      saving = false;
    }
  }

  async function remove() {
    removing = true;
    deleteError = '';
    try {
      await api.deleteBackup(deleting.id);
      notify(`Deleted the backup of “${deleting.name}”`, 'success');
      deleting = null;
      await loadBackups();
    } catch (e) {
      deleteError = e.message;
    } finally {
      removing = false;
    }
  }
</script>

{#if !list}
  <Box title="Backups" wide>
    {#if backups.error}
      <p class="alert" role="alert">{backups.error}</p>
      <button class="btn retry" type="button" onclick={loadBackups}>Try again</button>
    {:else}
      <p class="muted" role="status">Loading…</p>
    {/if}
  </Box>
{:else}
  <Box title="Backup folder" wide>
    {#if editing}
      <form onsubmit={save}>
        <div class="field">
          <label for="backup-folder">Folder on this Mac</label>
          <!-- svelte-ignore a11y_autofocus (opened by the user's own click) -->
          <input id="backup-folder" class="input mono" bind:value={folder} autofocus autocomplete="off" autocapitalize="off" spellcheck="false" disabled={saving} aria-invalid={!!folderError} />
          <p class="hint">For an external drive, for example <span class="mono">/Volumes/Backup/MacHarbor</span>. Backups made so far stay in the old folder.</p>
        </div>
        {#if folderError}<p class="alert" role="alert">{folderError}</p>{/if}
        <div class="line">
          <button class="btn btn-primary" type="submit" disabled={saving || !folder.trim()}>{#if saving}<span class="spinner" aria-hidden="true"></span>{/if}Save</button>
          <button class="btn" type="button" onclick={() => (editing = false)} disabled={saving}>Cancel</button>
        </div>
      </form>
    {:else}
      <div class="line">
        <span class="path mono">{list.folder}</span>
        {#if list.available}<span class="muted num">{formatBytes(list.freeBytes)} free</span>{/if}
        <button class="btn sm" type="button" onclick={edit} disabled={running}>Change</button>
      </div>
      {#if !list.available}
        <p class="alert gap" role="alert">{list.error}</p>
      {:else if list.sameDisk}
        <div class="banner gap">
          <Icon name="alert" />
          <div>The backups are on the same disk as your data. They help after a mistake or a bad update, but not when the disk fails. For that, choose a folder on an external drive.</div>
        </div>
      {/if}
      <p class="hint gap">Backups are not encrypted and contain passwords from the settings of your apps.</p>
    {/if}
  </Box>

  <AutoBackups auto={list.auto} />

  {#if list.job}
    <Box title={running ? 'In progress' : 'Last backup or restore'} wide><BackupJob job={list.job} /></Box>
  {/if}

  <Box title="Backups" meta={list.backups.length ? `${list.backups.length} · ${formatBytes(used)}` : ''} wide flush={list.backups.length > 0}>
    {#if list.backups.length}
      <div class="list">
        <table>
          <caption class="sr-only">Backups, newest first</caption>
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Type</th>
              <th scope="col">Created</th>
              <th scope="col">Size</th>
              <th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each list.backups as b (b.id)}
              <tr>
                <td class="name">
                  <strong>{b.name}</strong>
                  {#if TRIGGER_LABEL[b.trigger]}<small>{TRIGGER_LABEL[b.trigger]}</small>{/if}
                  {#if b.skipped.length}<small title={b.skipped.join('\n')}>without {isVM(b.kind) ? 'the installer disc' : b.skipped.length === 1 ? 'one folder' : `${b.skipped.length} folders`}</small>{/if}
                </td>
                <td class="muted nowrap">{BACKUP_KIND[b.kind] || b.kind}</td>
                <td class="num nowrap">{date(b.created)}</td>
                <td class="num nowrap">{formatBytes(b.bytes)}</td>
                <td class="acts">
                  <button class="btn sm" type="button" aria-label="Restore {b.name} from {date(b.created)}" disabled={running} onclick={() => (restoring = b)}>Restore</button>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete the backup of {b.name} from {date(b.created)}" disabled={running} onclick={() => { deleteError = ''; deleting = b; }}>
                    <Icon name="trash" />
                  </button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted">{list.available ? 'No backups yet. Open a container or a machine and choose “Back up now”.' : 'The backups are shown when the folder is available.'}</p>
    {/if}
  </Box>
{/if}

{#if restoring}
  <RestoreDialog backup={restoring} onclose={() => (restoring = null)} />
{/if}

{#if deleting}
  <Dialog title="Delete the backup of “{deleting.name}”?" danger locked={removing} onclose={() => (deleting = null)}>
    <p>The backup from {date(deleting.created)} ({formatBytes(deleting.bytes)}) will be deleted. This cannot be undone. “{deleting.name}” itself is not touched.</p>
    {#if deleteError}<p class="alert" role="alert"><strong>Could not delete:</strong> {deleteError}</p>{/if}
    {#snippet buttons()}
      <button class="btn" type="button" onclick={() => (deleting = null)} disabled={removing}>Cancel</button>
      <button class="btn btn-danger" type="button" onclick={remove} disabled={removing}>{#if removing}<span class="spinner" aria-hidden="true"></span>{/if}Delete backup</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2) var(--sp-3);
    font-size: 12.5px;
  }
  .path {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  form {
    display: grid;
    gap: var(--sp-3);
    max-width: 40rem;
  }
  .gap {
    margin-top: 10px;
  }
  .retry {
    margin-top: 10px;
  }
  .muted {
    color: var(--text-3);
  }
  .sm {
    min-height: 1.7rem;
    padding: 0 0.6rem;
    font-size: 12px;
  }
  .list {
    position: relative; /* holds the hidden texts for screen readers */
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
  }
  th,
  td {
    padding: 5px 8px;
    text-align: left;
    vertical-align: middle;
  }
  thead th {
    font-weight: 600;
    color: var(--text-2);
    background: var(--box-head);
    border-bottom: 1px solid var(--border);
  }
  tbody tr + tr td {
    border-top: 1px solid var(--box-head-border);
  }
  tbody tr:hover td {
    background: var(--surface-hover);
  }
  .name {
    width: 45%;
    overflow-wrap: anywhere;
  }
  .name small {
    display: block;
    font-size: 12px;
    color: var(--text-3);
  }
  .nowrap {
    white-space: nowrap;
  }
  .acts {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }
  .acts :global(.icon-btn) {
    vertical-align: middle;
  }

  /* Phones: two lines per backup, with the buttons on the right. */
  @media (max-width: 720px) {
    thead {
      display: none;
    }
    tr {
      position: relative;
      display: flex;
      flex-wrap: wrap;
      gap: 2px 10px;
      padding: 7px 118px 7px 8px;
    }
    tbody tr + tr {
      border-top: 1px solid var(--box-head-border);
    }
    tbody tr + tr td {
      border-top: 0;
    }
    td {
      padding: 0;
    }
    .name {
      flex: 1 0 100%;
      width: auto;
    }
    .acts {
      position: absolute;
      top: 50%;
      right: 8px;
      width: auto;
      transform: translateY(-50%);
    }
  }
</style>

<script>
  // Delete confirmation: the user must type the exact name. workload may also be
  // a Compose project from buildApps.
  import { api } from '../lib/api.js';
  import { twin } from '../lib/devices.js';
  import { allWorkloads, live, macName, placeName } from '../lib/live.svelte.js';
  import { BACKUP_KIND } from '../lib/backups.js';

  let { workload, onclose, ondeleted } = $props();
  let dialog;
  let typed = $state('');
  let busy = $state(false);
  let error = $state('');
  const project = $derived(workload.kind === 'compose');
  const place = $derived(placeName(workload)); // '' while there is only the Mac
  const other = $derived(place && twin(workload, allWorkloads(), live.devices, macName()));
  const stays = $derived(workload.device ? `Volumes and folders stay on ${place}.` : 'Volumes, folders and backups stay.');
  const matches = $derived(typed === workload.name);

  $effect(() => {
    dialog.showModal();
    return () => dialog?.open && dialog.close();
  });

  async function submit(e) {
    e.preventDefault();
    if (!matches || busy) return;
    busy = true;
    error = '';
    try {
      await (project ? api.removeProject(workload.ref) : api.remove(workload.id));
      dialog.close();
      ondeleted?.(workload);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  function cancel(e) {
    if (busy) {
      e.preventDefault(); // keep open while the delete runs
      return;
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="del-title" oncancel={cancel} onclose={() => onclose?.()}>
  <form onsubmit={submit}>
    <div class="hd">
      <h2 id="del-title">Delete {workload.kind === 'vm' ? 'virtual machine' : (BACKUP_KIND[workload.kind] || 'object')} “{workload.name}”{place ? ` on ${place}` : ''}?</h2>
    </div>
    <div class="bd">
      <p class="desc">
        This cannot be undone.
        {#if workload.kind === 'machine'}The machine's disk and all its data will be deleted.
        {:else if workload.kind === 'vm'}The virtual machine and its disk will be deleted.
        {:else if project}All its containers will be deleted ({workload.items.map((w) => w.name).join(', ')}), and its compose file if you created the project in MacHarbor. {stays}
        {:else}The container will be deleted. {stays}{/if}
      </p>
      {#if other}<p class="desc">“{workload.name}” on {other} is a different app. It is not touched.</p>{/if}
      <div class="field">
        <label for="del-name">Type <strong class="mono">{workload.name}</strong> to confirm</label>
        <input id="del-name" class="input mono" bind:value={typed} autocomplete="off" autocapitalize="off" spellcheck="false" disabled={busy} />
      </div>
      {#if error}<p class="alert" role="alert"><strong>Could not delete:</strong> {error}</p>{/if}
    </div>
    <div class="buttons">
      <button class="btn" type="button" onclick={() => dialog.close()} disabled={busy}>Cancel</button>
      <button class="btn btn-danger" type="submit" disabled={!matches || busy}>
        {#if busy}<span class="spinner" aria-hidden="true"></span>Deleting…{:else}{place ? `Delete from ${place}` : 'Delete permanently'}{/if}
      </button>
    </div>
  </form>
</dialog>

<style>
  /* A panel box as a modal window: grey title bar, body, button bar */
  dialog {
    width: min(28rem, calc(100vw - 2rem));
    padding: 0;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow-lg);
  }
  dialog::backdrop {
    background: var(--backdrop);
  }
  .hd {
    padding: 8px 12px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-left: 3px solid var(--danger);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  h2 {
    font-size: 13px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .bd {
    display: grid;
    gap: var(--sp-3);
    padding: 12px;
  }
  .desc {
    color: var(--text-2);
    font-size: 12.5px;
  }
  .field label {
    font-weight: 400;
    overflow-wrap: anywhere;
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--sp-2);
    padding: 8px 12px;
    background: var(--box-head);
    border-top: 1px solid var(--box-head-border);
    border-radius: 0 0 var(--radius) var(--radius);
  }
</style>

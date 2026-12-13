<script>
  // Modal to set, change or remove an object's console login. Both the new
  // console password and the panel password live only in this component's
  // state and are cleared when the dialog closes.
  import ConsoleLoginFields from './ConsoleLoginFields.svelte';
  import { api } from '../lib/api.js';
  import { consoleLoginError } from '../lib/forms.js';

  let { workload, mode, onclose, ondone } = $props();
  const removing = $derived(mode === 'remove');
  let dialog;
  let user = $state('');
  let password = $state('');
  let repeat = $state('');
  let panelPassword = $state('');
  let busy = $state(false);
  let error = $state('');

  const invalid = $derived(removing ? !panelPassword : !!consoleLoginError({ user, password, repeat }) || !panelPassword);

  $effect(() => {
    dialog.showModal();
    return () => dialog?.open && dialog.close();
  });

  function clear() {
    user = password = repeat = panelPassword = '';
  }

  async function submit(e) {
    e.preventDefault();
    if (invalid || busy) return;
    busy = true;
    error = '';
    try {
      if (removing) await api.removeConsoleLogin(workload.id, panelPassword);
      else await api.setConsoleLogin(workload.id, { user, password, panelPassword });
      dialog.close();
      ondone?.();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  function cancel(e) {
    if (busy) e.preventDefault();
  }

  function closed() {
    clear();
    onclose?.();
  }
</script>

<dialog bind:this={dialog} aria-labelledby="cl-title" oncancel={cancel} onclose={closed}>
  <form onsubmit={submit}>
    <div class="hd">
      <h2 id="cl-title">{removing ? 'Remove' : 'Set'} console login for “{workload.name}”</h2>
    </div>
    <div class="bd">
      {#if removing}
        <p class="desc">
          The console will ask for the panel account instead.
          {#if workload.kind === 'machine'}The Linux password stays set in the machine.{/if}
        </p>
      {:else}
        <ConsoleLoginFields prefix="cld" bind:user bind:password bind:repeat disabled={busy} />
        {#if workload.kind === 'machine'}<p class="hint">The user must already exist in the machine.</p>{/if}
      {/if}
      <div class="field">
        <label for="cld-panel">Panel password</label>
        <input id="cld-panel" class="input" type="password" bind:value={panelPassword} required autocomplete="current-password" disabled={busy} />
        <p class="hint">Confirm with your panel account password.</p>
      </div>
      {#if error}<p class="alert" role="alert"><strong>Could not {removing ? 'remove' : 'save'} the console login:</strong> {error}</p>{/if}
    </div>
    <div class="buttons">
      <button class="btn" type="button" onclick={() => dialog.close()} disabled={busy}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={invalid || busy}>
        {#if busy}<span class="spinner" aria-hidden="true"></span>Saving…{:else}{removing ? 'Remove' : 'Save'}{/if}
      </button>
    </div>
  </form>
</dialog>

<style>
  dialog {
    width: min(36rem, calc(100vw - 2rem));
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

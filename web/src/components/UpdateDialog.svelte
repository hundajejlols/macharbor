<script>
  // A newer release: its notes, the Update button, the steps of the install, and
  // then the Restart button. The release notes are shown as plain text, never as
  // HTML. onupdate starts the install and onrestart the restart; late means the
  // server did not come back.
  import { isInstalled, isRunning, plainNotes, safeReleaseURL, stepState, STEPS } from '../lib/update.js';

  let { status, late = false, onupdate, onrestart, onclose } = $props();
  let dialog;
  let closeButton = $state();
  let starting = $state(false);
  let refused = $state(''); // why the server did not do what the user asked
  const latest = $derived(String(status.latest || '').replace(/^v/, ''));
  const current = $derived(String(status.current || '').replace(/^v/, ''));
  const url = $derived(safeReleaseURL(status.url));
  const brew = $derived(status.method === 'brew');
  const running = $derived(isRunning(status));
  const installed = $derived(isInstalled(status));
  const restarting = $derived(status.state === 'restarting');
  const error = $derived(refused || (status.state === 'failed' ? status.error : ''));

  async function request(action) {
    if (starting || running) return;
    starting = true;
    refused = '';
    try {
      await action();
      closeButton?.focus(); // the button that was clicked goes away
    } catch (e) {
      refused = e.message;
    } finally {
      starting = false;
    }
  }

  $effect(() => {
    dialog.showModal();
    return () => dialog?.open && dialog.close();
  });
</script>

<dialog bind:this={dialog} aria-labelledby="upd-title" onclose={() => onclose?.()}>
  <div class="hd">
    <h2 id="upd-title">MacHarbor {latest} is {installed || restarting ? 'installed' : 'available'}</h2>
  </div>
  <div class="bd">
    <p class="desc">You are running {current}.</p>
    {#if status.notes}<pre class="notes">{plainNotes(status.notes)}</pre>{/if}
    {#if brew}
      <p class="desc">Installed with Homebrew: run <code>brew upgrade hundajejlols/macharbor/macharbor</code>.</p>
    {/if}
    {#if url}<p><a href={url} target="_blank" rel="noopener noreferrer">Release page</a></p>{/if}
    {#if installed}
      <p class="desc" role="status">
        MacHarbor keeps running {current} until you restart it. The restart signs everyone out and disconnects open
        consoles, and anything being created right now is cancelled. Containers and machines keep running.
      </p>
    {:else if restarting}
      <p class="wait" role="status"><span class="spinner" aria-hidden="true"></span>Restarting MacHarbor…</p>
    {:else if running}
      <ol class="steps" role="status" aria-label="Update progress">
        {#each STEPS as [step, label] (step)}
          {@const at = stepState(status, step)}
          <li class={at} aria-current={at === 'current' ? 'step' : undefined}>
            <span class="dot" aria-hidden="true">
              {#if at === 'current'}<span class="spinner"></span>{:else if at === 'done'}✓{:else}·{/if}
            </span>{label}
          </li>
        {/each}
      </ol>
    {:else if !brew}
      <p class="desc">
        The update is only installed now. MacHarbor keeps running {current} until you restart it.
      </p>
    {/if}
    {#if running && late}
      <p class="alert" role="alert">
        {#if restarting}
          MacHarbor has not come back yet. Look at its log on the Mac. To return to the previous version, run
          <code>macharbor update --rollback</code> there and start MacHarbor again.
        {:else}
          MacHarbor does not answer. Look at its log on the Mac.
        {/if}
      </p>
    {/if}
    {#if error && !running}<p class="alert" role="alert"><strong>MacHarbor was not {installed ? 'restarted' : 'updated'}:</strong> {error}</p>{/if}
  </div>
  <div class="buttons">
    <button class="btn" type="button" bind:this={closeButton} onclick={() => dialog.close()}>{#if installed}Later{:else if running || brew}Close{:else}Cancel{/if}</button>
    {#if installed}
      <button class="btn btn-primary" type="button" onclick={() => request(onrestart)} disabled={starting}>
        {#if starting}<span class="spinner" aria-hidden="true"></span>{/if}Restart
      </button>
    {:else if !brew && !running}
      <button class="btn btn-primary" type="button" onclick={() => request(onupdate)} disabled={starting}>
        {#if starting}<span class="spinner" aria-hidden="true"></span>{/if}Update to {latest}
      </button>
    {/if}
  </div>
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
    border-left: 3px solid var(--accent);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  h2 {
    font-size: 13px;
    font-weight: 600;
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
  .notes {
    max-height: 18rem;
    overflow: auto;
    margin: 0;
    padding: 8px;
    border: 1px solid var(--box-head-border);
    border-radius: var(--radius);
    background: var(--box-head);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .steps {
    display: grid;
    gap: 4px;
    margin: 0;
    padding: 0;
    list-style: none;
    font-size: 12.5px;
  }
  .steps li {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
  }
  .steps .todo {
    color: var(--text-3);
  }
  .steps .current {
    font-weight: 600;
  }
  .wait {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    font-size: 12.5px;
    font-weight: 600;
  }
  .dot {
    display: inline-grid;
    place-items: center;
    width: 1rem;
    color: var(--accent);
  }
  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: var(--sp-2);
    padding: 8px 12px;
    background: var(--box-head);
    border-top: 1px solid var(--box-head-border);
    border-radius: 0 0 var(--radius) var(--radius);
  }
</style>

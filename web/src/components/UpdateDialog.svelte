<script>
  // Read-only details of a newer release: notes, link, how to get it.
  // The release notes are shown as plain text, never as HTML.
  import { safeReleaseURL } from '../lib/update.js';

  let { status, onclose } = $props();
  let dialog;
  const latest = $derived(String(status.latest || '').replace(/^v/, ''));
  const current = $derived(String(status.current || '').replace(/^v/, ''));
  const url = $derived(safeReleaseURL(status.url));

  $effect(() => {
    dialog.showModal();
    return () => dialog?.open && dialog.close();
  });
</script>

<dialog bind:this={dialog} aria-labelledby="upd-title" onclose={() => onclose?.()}>
  <div class="hd">
    <h2 id="upd-title">MacHarbor {latest} is available</h2>
  </div>
  <div class="bd">
    <p class="desc">You are running {current}.</p>
    {#if status.notes}<pre class="notes">{status.notes}</pre>{/if}
    {#if status.method === 'brew'}
      <p class="desc">Installed with Homebrew: run <code>brew upgrade hundajejlols/macharbor/macharbor</code>.</p>
    {/if}
    {#if url}<p><a href={url} target="_blank" rel="noopener noreferrer">Release page</a></p>{/if}
  </div>
  <div class="buttons">
    <button class="btn" type="button" onclick={() => dialog.close()}>Close</button>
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

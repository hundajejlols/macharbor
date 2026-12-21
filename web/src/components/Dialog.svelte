<script>
  // A panel box as a modal window: grey title bar, body, button bar.
  // danger: red edge; locked: Esc does not close it. The caller closes it by
  // removing it; onclose is called when the user does.
  let { title, danger = false, locked = false, onclose, children, buttons } = $props();
  let dialog;
  const uid = $props.id();

  $effect(() => {
    dialog.showModal();
    return () => dialog?.open && dialog.close();
  });
</script>

<dialog
  bind:this={dialog}
  class:danger
  aria-labelledby="{uid}-title"
  oncancel={(e) => locked && e.preventDefault()}
  onclose={() => onclose?.()}
>
  <h2 id="{uid}-title">{title}</h2>
  <div class="bd">{@render children()}</div>
  <div class="buttons">{@render buttons()}</div>
</dialog>

<style>
  dialog {
    width: min(34rem, calc(100vw - 2rem));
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
  h2 {
    padding: 8px 12px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-left: 3px solid var(--accent);
    border-radius: var(--radius) var(--radius) 0 0;
    font-size: 13px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .danger h2 {
    border-left-color: var(--danger);
  }
  .bd {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-3);
    padding: 12px;
    font-size: 12.5px;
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

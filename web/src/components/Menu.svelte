<script>
  // A button that opens a short list of links and buttons. Escape closes it and
  // returns to the button; so does choosing an entry.
  import { dismissable } from '../lib/dismiss.js';
  import { insideWindow } from '../lib/menu.js';

  let { button, children, label = undefined, title = undefined, class: cls = 'btn' } = $props();
  let open = $state(false);
  let toggle = $state();
  const uid = $props.id();

  function close(e) {
    open = false;
    if (e?.type === 'keydown') toggle?.focus();
  }

  function onpick(e) {
    if (!e.target.closest('a, button')) return;
    // A dialog that opens now gives the focus back to the button.
    toggle?.focus();
    open = false;
  }
</script>

<span class="pop" onfocusout={(e) => !e.currentTarget.contains(e.relatedTarget) && e.relatedTarget && (open = false)}>
  <button class={cls} type="button" bind:this={toggle} aria-expanded={open} aria-controls={open ? uid : undefined} aria-label={label} {title} onclick={() => (open = !open)}>
    {@render button()}
  </button>
  {#if open}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions (the entries inside handle keys) -->
    <span class="menu" id={uid} onclick={onpick} use:insideWindow use:dismissable={{ onclose: close, ignore: () => [toggle] }}>{@render children()}</span>
  {/if}
</span>

<style>
  .pop {
    position: relative;
    display: inline-block;
  }
  .menu {
    position: absolute;
    right: 0;
    top: calc(100% + 4px);
    z-index: 30;
    min-width: 200px;
    max-width: calc(100vw - 16px);
    padding: 4px 0;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
    background: var(--surface);
    box-shadow: var(--shadow-lg);
    text-align: left;
  }
  .menu :global(:is(a, button)) {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 32px;
    padding: 0 12px;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    white-space: nowrap;
    cursor: pointer;
  }
  .menu :global(:is(a, button):hover:not(:disabled)) {
    background: var(--surface-hover);
    text-decoration: none;
  }
  .menu :global(:is(a, button):focus-visible) {
    outline-offset: -2px;
  }
  .menu :global(button:disabled) {
    color: var(--text-3);
    cursor: not-allowed;
  }
  .menu :global(.del) {
    color: var(--danger);
    border-top: 1px solid var(--border);
  }
  @media (max-width: 720px) {
    .menu :global(:is(a, button)) {
      min-height: 44px;
    }
  }
</style>

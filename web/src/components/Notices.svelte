<script>
  import Icon from './Icon.svelte';
  import { dismiss, notices } from '../lib/notices.svelte.js';
</script>

<div class="notices" role="status" aria-live="polite">
  {#each notices as n (n.id)}
    <div class="notice notice-{n.kind}">
      <span class="text">{n.text}</span>
      <button class="icon-btn" type="button" aria-label="Close notification" onclick={() => dismiss(n.id)}>
        <Icon name="close" size={14} />
      </button>
    </div>
  {/each}
</div>

<style>
  .notices {
    position: fixed;
    right: var(--sp-4);
    bottom: calc(var(--sp-4) + var(--tasks-h, 0px));
    z-index: 50;
    display: grid;
    gap: var(--sp-2);
    width: min(24rem, calc(100vw - 2rem));
  }
  /* Classic look: a small panel box with a coloured edge per kind */
  .notice {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    min-height: 2.5rem;
    padding: 4px 4px 4px 12px;
    border: 1px solid var(--border-strong);
    border-left: 4px solid var(--accent);
    border-radius: var(--radius);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow-lg);
    font-size: 12.5px;
  }
  .notice-success {
    border-left-color: var(--state-running);
    background: var(--success-soft);
  }
  .notice-error {
    border-left-color: var(--danger);
    background: var(--danger-soft);
  }
  .text {
    flex: 1;
    overflow-wrap: anywhere;
  }
</style>

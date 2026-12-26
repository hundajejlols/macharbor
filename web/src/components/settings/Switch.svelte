<script>
  let { on, label, disabled = false, onchange } = $props();
</script>

<button type="button" class="switch" role="switch" aria-checked={on} aria-label={label} {disabled} onclick={() => onchange(!on)}>
  <i></i><span>{on ? 'On' : 'Off'}</span>
</button>

<style>
  .switch {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    padding: 0;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }
  .switch:disabled {
    cursor: not-allowed;
    opacity: 0.55;
  }
  i {
    position: relative;
    width: 32px;
    height: 16px;
    border-radius: 8px;
    background: var(--state-stopped);
  }
  i::after {
    content: '';
    position: absolute;
    top: 2px;
    left: 2px;
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: var(--surface);
    transition: left 0.12s;
  }
  [aria-checked='true'] i {
    background: var(--accent);
  }
  [aria-checked='true'] i::after {
    left: 18px;
  }
  span {
    min-width: 24px;
    text-align: left;
  }
  @media (max-width: 720px) {
    .switch {
      min-height: 44px;
    }
  }
</style>

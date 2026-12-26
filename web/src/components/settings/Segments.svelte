<script>
  // One of a few choices, all of them in sight. options: [{ value, label }]
  let { value, options, label, onchange } = $props();
</script>

<div class="seg" role="group" aria-label={label}>
  {#each options as o (o.value)}
    <button type="button" aria-pressed={o.value === value} onclick={() => onchange(o.value)}>{o.label}</button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    border: 1px solid var(--input-border);
    border-radius: var(--radius);
  }
  button {
    min-height: 30px;
    padding: 0 12px;
    border: 0;
    border-left: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }
  button:first-child {
    border-left: 0;
    border-radius: 3px 0 0 3px;
  }
  button:last-child {
    border-radius: 0 3px 3px 0;
  }
  button:hover {
    background: var(--surface-hover);
  }
  button[aria-pressed='true'] {
    background: var(--selected);
    color: var(--selected-text);
    font-weight: 600;
  }
  @media (max-width: 720px) {
    button {
      min-height: 42px;
    }
  }
</style>

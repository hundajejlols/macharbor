<script>
  // Submit area for creation forms: error, busy notice, buttons.
  import { link } from '../lib/router.svelte.js';

  let { busy, error, label, disabled = false, busyText = 'Pulling the image can take a few minutes…' } = $props();
</script>

{#if error}<p class="alert" role="alert"><strong>Could not create:</strong> {error}</p>{/if}
<div class="footer">
  {#if busy}<p class="busy" role="status"><span class="spinner" aria-hidden="true"></span>{busyText}</p>{/if}
  <a class="btn" href="/" use:link>Cancel</a>
  <button class="btn btn-primary" type="submit" disabled={busy || disabled}>
    {#if busy}Creating…{:else}{label}{/if}
  </button>
</div>

<style>
  .footer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--sp-2);
    padding-top: var(--sp-3);
    border-top: 1px solid var(--box-head-border);
  }
  .busy {
    display: inline-flex;
    align-items: center;
    gap: var(--sp-2);
    margin-right: auto;
    color: var(--text-2);
    font-size: 12.5px;
  }
</style>

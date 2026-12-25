<script>
  // The message under a field. The field names it in aria-describedby.
  import Icon from './Icon.svelte';

  let { id, text } = $props();
</script>

{#if text}<p {id} class="err"><Icon name="alert" size={14} /><span>{text}</span></p>{/if}

<style>
  .err {
    display: flex;
    gap: 8px;
    color: var(--danger);
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .err :global(.icon) {
    margin-top: 2px;
  }
</style>

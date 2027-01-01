<script>
  // A command to run somewhere else, with a button that copies it.
  import Icon from './Icon.svelte';
  import { notify } from '../lib/notices.svelte.js';

  let { text, label = 'Copy command' } = $props();

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      notify('Command copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

<div class="cmd"><code>{text}</code><button class="btn" type="button" onclick={copy}><Icon name="copy" size={14} />{label}</button></div>

<style>
  .cmd {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 8px 8px 8px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
  }
  code {
    flex: 1;
    min-width: 0;
    padding: 8px 0;
    font-size: 12.5px;
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    .cmd {
      flex-direction: column;
      align-items: stretch;
    }
  }
</style>

<script>
  // What is wrong with a device, and what to do about it. Nothing when it is fine.
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { deviceBanner } from '../lib/devices.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link } from '../lib/router.svelte.js';

  let { device } = $props();
  const note = $derived(deviceBanner(device));

  async function retry() {
    try {
      await api.retryDevice(device.id);
    } catch (e) {
      notify(e.message, 'error');
    }
  }
</script>

{#if device.link === 'connecting'}
  <p class="wait" role="status"><span class="spinner" aria-hidden="true"></span>Connecting to {device.name}…</p>
{:else if note}
  <div class="banner" role="status">
    <Icon name="alert" />
    <p><strong>{note.title}</strong> {note.text}</p>
    {#if note.action === 'retry'}<button class="btn" type="button" onclick={retry}>Try again</button>
    {:else if note.action === 'pair'}<a class="btn" href="/new/device" use:link>Add it again</a>{/if}
  </div>
{/if}

<style>
  .wait {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 24px;
    color: var(--text-2);
  }
  .banner {
    align-items: center;
    gap: 12px;
    margin-bottom: 24px;
    padding: 8px 8px 8px 12px;
  }
  p {
    flex: 1;
    min-width: 0;
    padding: 4px 0;
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    .banner {
      flex-wrap: wrap;
    }
    .banner p {
      flex-basis: 70%;
    }
    .btn {
      margin-left: 28px;
    }
  }
</style>

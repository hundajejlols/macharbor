<script>
  // Where an app answers: its TCP ports, with the main one to open.
  import Icon from './Icon.svelte';
  import { appPorts, mainPort } from '../lib/apps.js';
  import { notify } from '../lib/notices.svelte.js';

  let { app } = $props();
  const ports = $derived(appPorts(app));
  const main = $derived(mainPort(app));
  const hostname = typeof location === 'undefined' ? '' : location.hostname;

  async function copy(port) {
    try {
      await navigator.clipboard.writeText(`http://${hostname}:${port}`);
      notify('Address copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

{#if ports.length}
  <ul class="addrs">
    {#each ports as { port, live: on } (port)}
      <li>
        <span class="c">
          {#if on}<a class="u num" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer">{hostname}:<b>{port}</b></a>
          {:else}<span class="u num off">{hostname}:<b>{port}</b></span>{/if}
          <button class="icon-btn" type="button" title="Copy address" aria-label="Copy address with port {port}" onclick={() => copy(port)}><Icon name="copy" /></button>
        </span>
        {#if on && port === main.port}
          <a class="btn btn-primary open" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} />Open {app.name}</a>
        {/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .addrs {
    display: grid;
    gap: 8px;
    margin: 0 0 24px;
    padding: 0;
    list-style: none;
  }
  .addrs li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
  }
  .c {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }
  .u {
    min-width: 0;
    color: var(--text-2);
    font-size: 15px;
    overflow-wrap: anywhere;
  }
  .u b {
    color: var(--text);
    font-size: 20px;
    font-weight: 600;
  }
  .off,
  .off b {
    color: var(--text-3);
    font-weight: 400;
  }
  @media (max-width: 720px) {
    .c,
    .open {
      width: 100%;
      justify-content: space-between;
    }
    .open {
      justify-content: center;
    }
  }
</style>

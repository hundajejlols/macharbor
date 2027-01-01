<script>
  // Where an app answers: its TCP ports (for containers), or its IP address
  // and Display action (for virtual machines).
  import Icon from './Icon.svelte';
  import { appPorts, mainPort } from '../lib/apps.js';
  import { hostFor } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link } from '../lib/router.svelte.js';

  let { app } = $props();
  const vm = $derived(app.kind === 'vm' ? app.items[0] : null);
  const ports = $derived(appPorts(app));
  const main = $derived(mainPort(app));
  const hostname = $derived(hostFor(app));

  async function copy(text, message = 'Address copied') {
    try {
      await navigator.clipboard.writeText(text);
      notify(message, 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

{#if vm}
  {#if vm.state === 'running' || vm.ip}
    <div class="vm-addr">
      {#if vm.ip}
        <span class="c">
          <span class="ip num">{vm.ip}</span>
          <button
            class="icon-btn"
            type="button"
            title="Copy IP address"
            aria-label="Copy IP address {vm.ip}"
            onclick={() => copy(vm.ip, 'IP address copied')}
          ><Icon name="copy" /></button>
        </span>
      {/if}
      {#if vm.state === 'running'}
        <a class="btn btn-primary open" href="{app.href}?tab=display" use:link>
          <Icon name="display" size={14} />Open display
        </a>
      {/if}
    </div>
  {/if}
{:else if ports.length}
  <ul class="addrs">
    {#each ports as { port, live: on } (port)}
      <li>
        <span class="c">
          {#if on}<a class="u num" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer">{hostname}:<b>{port}</b></a>
          {:else}<span class="u num off">{hostname}:<b>{port}</b></span>{/if}
          <button class="icon-btn" type="button" title="Copy address" aria-label="Copy address with port {port}" onclick={() => copy(`http://${hostname}:${port}`)}><Icon name="copy" /></button>
        </span>
        {#if on && port === main.port}
          <a class="btn btn-primary open" href="http://{hostname}:{port}" target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} />Open {app.name}</a>
        {/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .vm-addr {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
    margin-bottom: 24px;
  }
  .ip {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--text);
  }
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

<script>
  // Settings of a virtual machine that change after its creation: whether it
  // starts with the Mac, and its installer disc.
  import { api } from '../lib/api.js';
  import { refresh } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';

  let { workload } = $props();
  let busy = $state('');

  async function run(name, call) {
    busy = name;
    try {
      await call();
    } catch (e) {
      notify(e.message, 'error');
    }
    await refresh();
    busy = '';
  }

  function toggle(e) {
    const box = e.currentTarget;
    const on = box.checked;
    run('auto', () => api.setAutoStart(workload.id, on)).then(() => (box.checked = !!workload.autoStart));
  }
</script>

{#if workload.iso}
  <section>
    <div class="sec-hd"><h2>Installer disc</h2></div>
    <p class="name">{workload.iso}</p>
    <p class="note">Eject it when the system is installed. The file stays on this Mac.</p>
    <button class="btn sm" type="button" disabled={!!busy} onclick={() => run('eject', () => api.ejectISO(workload.id))}>
      {#if busy === 'eject'}<span class="spinner" aria-hidden="true"></span>{/if}Eject
    </button>
  </section>
{/if}
<section>
  <div class="sec-hd"><h2>Startup</h2></div>
  <label>
    <input type="checkbox" checked={!!workload.autoStart} disabled={!!busy} onchange={toggle} aria-describedby="vm-auto-hint" />
    Start with this Mac
  </label>
  <p id="vm-auto-hint" class="note">After a restart of the Mac, once MacHarbor runs.</p>
</section>

<style>
  label {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    cursor: pointer;
  }
  input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .name {
    overflow-wrap: anywhere;
  }
  .note {
    color: var(--text-3);
    font-size: 12px;
  }
  .btn {
    margin-top: var(--sp-3);
  }
</style>

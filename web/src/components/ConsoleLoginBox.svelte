<script>
  // The section with the console login of a container or machine: shows
  // whose login the console asks for and opens the set/change/remove dialog.
  import ConsoleLoginDialog from './ConsoleLoginDialog.svelte';
  import { api } from '../lib/api.js';
  import { consoleLoginLabel, vmLoginNote } from '../lib/console.js';

  let { workload } = $props();
  let info = $state(null);
  let error = $state('');
  let dialog = $state(''); // '' | 'set' | 'remove'
  let seq = 0;

  // Loads on mount and again whenever another object is opened, but not at every
  // update of the live list, which makes a new workload object each time.
  const id = $derived(workload.id);
  $effect(() => {
    load(id);
  });

  async function load(id) {
    const mine = ++seq;
    info = null;
    error = '';
    try {
      const out = await api.consoleLogin(id);
      if (mine === seq) info = out;
    } catch (e) {
      if (mine === seq) error = e.message;
    }
  }

  const own = $derived(info?.set && info.source !== 'compose');
</script>

<section>
  <div class="sec-hd"><h2>Console login</h2></div>
  {#if error}
    <p class="alert" role="alert"><strong>Could not load the console login:</strong> {error}</p>
  {:else if !info}
    <p class="msg" role="status"><span class="spinner" aria-hidden="true"></span> Loading…</p>
  {:else}
    <p class="label">{consoleLoginLabel(info)}</p>
    {#if info.source === 'compose'}
      <p class="note">This login belongs to the Compose project and is changed there.</p>
    {/if}
    {#if info.mode === 'vm'}
      {#if vmLoginNote(workload) === 'created'}
        <p class="note">Created with the user <b>{workload.loginUser}</b>. To change the password, run <code>passwd</code> in the console.</p>
      {:else if vmLoginNote(workload) === 'image'}
        <p class="note">This image comes with the user <b>admin</b> and the password <b>admin</b>. To change it, run <code>passwd</code> in the console.</p>
      {/if}
    {:else}
      <div class="row">
        <button class="btn sm" type="button" onclick={() => (dialog = 'set')}>{info.set ? 'Change' : 'Set console login'}</button>
        {#if own}<button class="btn sm" type="button" onclick={() => (dialog = 'remove')}>Remove</button>{/if}
      </div>
    {/if}
  {/if}
</section>

{#if dialog}
  <ConsoleLoginDialog
    {workload}
    mode={dialog}
    onclose={() => (dialog = '')}
    ondone={() => load(id)}
  />
{/if}

<style>
  .label {
    overflow-wrap: anywhere;
  }
  .note {
    margin-top: var(--sp-2);
    color: var(--text-3);
    font-size: 12px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-2);
    margin-top: var(--sp-3);
  }
  .msg {
    color: var(--text-2);
  }
</style>

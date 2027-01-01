<script>
  // "Change name or address" and "Remove device".
  import { tick } from 'svelte';
  import CopyLine from './CopyLine.svelte';
  import Dialog from './Dialog.svelte';
  import FieldError from './FieldError.svelte';
  import { api } from '../lib/api.js';
  import { live } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import { navigate } from '../lib/router.svelte.js';

  let { device, mode, onclose } = $props(); // mode: change | remove
  // svelte-ignore state_referenced_locally (the form starts from what is now)
  let name = $state(device.name);
  // svelte-ignore state_referenced_locally
  let address = $state(device.address);
  let busy = $state(false);
  let error = $state({ field: '', text: '' });
  let trusted = $state(false); // removed here, but the device was not told
  const off = $derived(device.link !== 'online');
  const shownName = $derived(device.name);

  async function save(e) {
    e.preventDefault();
    if (busy) return;
    busy = true;
    error = { field: '', text: '' };
    try {
      await api.changeDevice(device.id, name, address);
      onclose();
    } catch (err) {
      busy = false; // a disabled field takes no focus
      error = { field: err.field, text: err.message };
      await tick();
      document.getElementById(`dev-${err.field}`)?.focus();
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (busy) return;
    busy = true;
    error = { field: '', text: '' };
    const { id } = device;
    try {
      const { told } = await api.removeDevice(id);
      if (told || off) leave(id);
      else trusted = true; // it was not announced before
    } catch (err) {
      error = { field: '', text: err.message };
    } finally {
      busy = false;
    }
  }

  function leave(id) {
    live.devices = live.devices.filter((d) => d.id !== id);
    notify(`Removed ${shownName}`, 'success');
    onclose();
    navigate('/', { replace: true });
  }
</script>

{#if mode === 'change'}
  <Dialog title="Change {device.name}" locked={busy} {onclose}>
    <form id="dev-form" onsubmit={save} novalidate>
      <div class="field">
        <label for="dev-name">Name in MacHarbor</label>
        <input id="dev-name" class="input" bind:value={name} maxlength="40" autocomplete="off" disabled={busy} aria-invalid={error.field === 'name' ? 'true' : undefined} aria-describedby={error.field === 'name' ? 'dev-name-e' : undefined} />
        <FieldError id="dev-name-e" text={error.field === 'name' ? error.text : ''} />
      </div>
      <div class="field">
        <label for="dev-address">Address</label>
        <input id="dev-address" class="input" bind:value={address} autocomplete="off" autocapitalize="off" spellcheck="false" disabled={busy} aria-invalid={error.field === 'address' ? 'true' : undefined} aria-describedby={error.field === 'address' ? 'dev-address-e' : undefined} />
        <FieldError id="dev-address-e" text={error.field === 'address' ? error.text : ''} />
      </div>
      {#if error.text && !error.field}<p class="alert" role="alert">{error.text}</p>{/if}
    </form>
    {#snippet buttons()}
      <button class="btn" type="button" onclick={onclose} disabled={busy}>Cancel</button>
      <button class="btn btn-primary" type="submit" form="dev-form" disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span>Checking…{:else}Save{/if}</button>
    {/snippet}
  </Dialog>
{:else}
  <Dialog title={trusted ? `${device.name} was removed` : `Remove ${device.name} from MacHarbor?`} danger locked={busy} onclose={() => (trusted ? leave(device.id) : onclose())}>
    {#if !trusted}<p>Its apps stay on the device and keep running. They only leave this panel.</p>{/if}
    {#if off || trusted}
      <p><strong>{device.name} does not answer, so it will still trust this Mac.</strong> When it is on, run this on the device:</p>
      <CopyLine text="sudo macharbor-agent unpair" label="Copy" />
    {/if}
    {#if error.text}<p class="alert" role="alert">{error.text}</p>{/if}
    {#snippet buttons()}
      {#if trusted}
        <button class="btn btn-primary" type="button" onclick={() => leave(device.id)}>Close</button>
      {:else}
        <button class="btn" type="button" onclick={onclose} disabled={busy}>Cancel</button>
        <button class="btn btn-danger" type="button" onclick={remove} disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span>Removing…{:else}Remove device{/if}</button>
      {/if}
    {/snippet}
  </Dialog>
{/if}

<style>
  form {
    display: grid;
    gap: 16px;
  }
</style>

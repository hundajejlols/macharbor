<script>
  // Connects a Linux device in three steps: a command on it, its address and
  // code, done.
  import { tick } from 'svelte';
  import CopyLine from '../components/CopyLine.svelte';
  import FieldError from '../components/FieldError.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api.js';
  import { INSTALL_COMMAND, deviceHref, deviceView } from '../lib/devices.js';
  import { formatBytes } from '../lib/format.js';
  import { live } from '../lib/live.svelte.js';
  import { link, navigate } from '../lib/router.svelte.js';

  const STEPS = ['Run a command on the device', 'Enter the address and code', 'Connected'];
  let step = $state(0);
  let address = $state('');
  let code = $state('');
  let busy = $state(false);
  let error = $state({ field: '', text: '' });
  let added = $state(null);
  let name = $state('');

  // The newest state of the added device; its readings come a moment later.
  const device = $derived(added && (live.devices.find((d) => d.id === added.id) || added));
  const docker = $derived(device?.engines.find((e) => e.engine === 'docker') || device?.info?.docker);

  async function go(n) {
    step = n;
    error = { field: '', text: '' };
    await tick();
    document.getElementById(n === 1 ? 'dev-address' : 'step-title')?.focus();
  }

  async function connect(e) {
    e.preventDefault();
    if (busy) return;
    if (!address.trim() || !code.trim()) {
      const field = address.trim() ? 'code' : 'address';
      error = { field, text: field === 'code' ? 'Enter the code that the device shows.' : 'Enter the address that the device shows.' };
      document.getElementById(`dev-${field}`)?.focus();
      return;
    }
    busy = true;
    error = { field: '', text: '' };
    try {
      added = deviceView(await api.addDevice(address, code));
      name = added.name;
      code = '';
      await go(2);
    } catch (err) {
      busy = false;
      error = { field: err.field, text: err.message };
      await tick();
      document.getElementById(`dev-${err.field}`)?.focus();
    } finally {
      busy = false;
    }
  }

  async function finish(e) {
    e.preventDefault();
    if (busy) return;
    busy = true;
    try {
      if (name.trim() !== device.name) await api.changeDevice(device.id, name, device.address);
      navigate(deviceHref(device.id));
    } catch (err) {
      busy = false;
      error = { field: 'name', text: err.message };
      await tick();
      document.getElementById('dev-name')?.focus();
    } finally {
      busy = false;
    }
  }
</script>

<main class="page">
  <div class="page-hd line"><h1>Add device</h1></div>
  <ol class="steps" aria-label="Steps">
    {#each STEPS as s, i (s)}<li aria-current={i === step ? 'step' : undefined}>{s}</li>{/each}
  </ol>
  {#if step === 0}
    <div class="wiz">
      <h2 id="step-title" tabindex="-1">Run this on the device</h2>
      <p>Sign in to your Raspberry Pi or other Linux computer, paste this command and press Enter.</p>
      <CopyLine text={INSTALL_COMMAND} />
      <p class="hint">Works on DietPi, Raspberry Pi OS and Debian 12 or newer, 64-bit. It also installs Docker and Docker Compose if they are missing.</p>
      <p class="hint">This adds a small background service. Whoever controls it controls the whole device, so it accepts only this Mac.</p>
      <p>When it finishes, it prints an address and a code.</p>
      <div class="row"><button class="btn btn-primary" type="button" onclick={() => go(1)}>I have the code</button><a class="btn" href="/" use:link>Cancel</a></div>
    </div>
  {:else if step === 1}
    <form class="wiz" onsubmit={connect} novalidate>
      <h2>Enter what the device printed</h2>
      <div class="field">
        <label for="dev-address">Address</label>
        <input id="dev-address" class="input short" bind:value={address} placeholder="192.0.2.24 or raspberrypi.local" autocomplete="off" autocapitalize="off" spellcheck="false" disabled={busy} aria-invalid={error.field === 'address' ? 'true' : undefined} aria-describedby={error.field === 'address' ? 'dev-address-e' : undefined} />
        <FieldError id="dev-address-e" text={error.field === 'address' ? error.text : ''} />
      </div>
      <div class="field">
        <label for="dev-code">Code</label>
        <input id="dev-code" class="input short code" bind:value={code} placeholder="XXXX-XXXX-XXXX-XXXX" autocomplete="off" autocapitalize="characters" spellcheck="false" disabled={busy} aria-invalid={error.field === 'code' ? 'true' : undefined} aria-describedby={error.field === 'code' ? 'dev-code-e dev-code-h' : 'dev-code-h'} />
        <FieldError id="dev-code-e" text={error.field === 'code' ? error.text : ''} />
        <p class="hint" id="dev-code-h">16 letters and numbers. To get a new code, run <span class="mono">sudo macharbor-agent pair</span> on the device.</p>
      </div>
      <p class="hint">The first time, macOS asks on the Mac’s own screen if MacHarbor may find devices on your local network. Choose Allow.</p>
      {#if error.text && !error.field}<p class="alert" role="alert">{error.text}</p>{/if}
      <div class="row">
        <button class="btn btn-primary" type="submit" disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span>Connecting…{:else}Connect{/if}</button>
        <button class="btn" type="button" disabled={busy} onclick={() => go(0)}>Back</button>
      </div>
    </form>
  {:else}
    <form class="wiz" onsubmit={finish} novalidate>
      <h2 class="ok" id="step-title" tabindex="-1"><Icon name="check" size={20} />{device.name} is connected</h2>
      <dl>
        <dt>System</dt><dd>{device.info?.system || 'Linux'}</dd>
        {#if device.host}
          <dt>Memory</dt><dd>{formatBytes(device.host.memTotal)}</dd>
          <dt>Free disk</dt><dd>{formatBytes(device.host.diskTotal - device.host.diskUsed)}</dd>
        {/if}
        <dt>Docker</dt><dd>{docker?.available ? 'Running' : docker?.reason || 'Not running'}{device.info && !device.info.compose ? ', without Docker Compose' : ''}</dd>
      </dl>
      <div class="field">
        <label for="dev-name">Name in MacHarbor</label>
        <input id="dev-name" class="input short" bind:value={name} maxlength="40" autocomplete="off" disabled={busy} aria-invalid={error.field === 'name' ? 'true' : undefined} aria-describedby={error.field === 'name' ? 'dev-name-e' : undefined} />
        <FieldError id="dev-name-e" text={error.field === 'name' ? error.text : ''} />
      </div>
      <div class="row"><button class="btn btn-primary" type="submit" disabled={busy}>Open {name.trim() || device.name}</button></div>
    </form>
  {/if}
</main>

<style>
  .steps {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 24px;
    margin: 0 0 24px;
    padding: 0 0 12px;
    border-bottom: 1px solid var(--border);
    list-style: decimal inside;
    color: var(--text-3);
  }
  .steps [aria-current] {
    color: var(--text);
    font-weight: 600;
  }
  .wiz {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
    max-width: 640px;
  }
  h2 {
    font-size: 15px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  h2:focus {
    outline: none;
  }
  .ok {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--success);
  }
  .short {
    max-width: 22rem;
  }
  .code {
    font-family: var(--mono);
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }
  .code::placeholder {
    text-transform: none;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  dl {
    display: grid;
    grid-template-columns: 120px minmax(0, 1fr);
    gap: 8px 16px;
    margin: 0;
  }
  dt {
    color: var(--text-3);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
</style>

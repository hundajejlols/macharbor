<script>
  import { api } from '../../lib/api.js';
  import { notify } from '../../lib/notices.svelte.js';
  import { newAddress, portError } from '../../lib/settings.js';
  import { panelURLs } from '../../lib/setup.js';
  import Dialog from '../Dialog.svelte';
  import FieldError from '../FieldError.svelte';
  import Row from './Row.svelte';

  let { s } = $props();

  let tailscale = $state(null); // the choice that is not saved yet
  let port = $state(null); // the text that is not saved yet
  let wrong = $state(''); // what is wrong with the port
  let ask = $state(''); // tailscale, port or cert: the question that is open
  let over = $state(''); // the same, when this page cannot go on
  let busy = $state(false);
  let error = $state('');

  const v = $derived(s.view);
  const portText = $derived(port ?? String(v.port));
  const urls = $derived(panelURLs(v.urls ?? [], v.allowTailscale));
  const home = $derived(panelURLs(v.urls ?? [], false).findLast(() => true)?.url);
  const expires = $derived(new Date(v.certExpires).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' }));

  function question(name) {
    error = '';
    ask = name;
  }

  // go does what the open question asks for.
  async function go(change) {
    if (busy) return;
    busy = true;
    error = '';
    try {
      await change();
      over = ask;
      ask = '';
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  async function saveTailscale() {
    if (!tailscale && v.viaTailscale) return question('tailscale');
    if (await s.save('tailscale', { allowTailscale: tailscale })) tailscale = null;
  }

  function savePort(e) {
    e.preventDefault();
    wrong = portError(portText.trim());
    if (wrong) document.getElementById('set-port')?.focus();
    else question('port');
  }

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      notify('Copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

{#snippet choice(value, text)}
  <label class="choice">
    <input type="radio" name="set-tailscale" checked={(tailscale ?? v.allowTailscale) === value} disabled={s.busy || v.tailscaleFlag} onchange={() => (tailscale = value === v.allowTailscale ? null : value)} />
    <span>{text}</span>
  </label>
{/snippet}

<section class="group">
  <h2>Access</h2>
  <Row {s} id="tailscale" title="Who can reach the panel" text="Never the open internet. You are connected over {v.viaTailscale ? 'Tailscale' : 'your home network'} now.">
    <div role="radiogroup" aria-label="Who can reach the panel">
      {@render choice(false, 'Devices in my home network')}
      {@render choice(true, 'Also my own devices away from home, over Tailscale')}
    </div>
    {#if v.tailscaleFlag}<p class="hint">Set by --allow-tailscale when MacHarbor was started, so it cannot be changed here.</p>{/if}
    {#if tailscale !== null}
      <div class="savebar">
        <button class="btn btn-primary" type="button" disabled={s.busy} onclick={saveTailscale}>Save</button>
        <button class="btn" type="button" disabled={s.busy} onclick={() => (tailscale = null)}>Cancel</button>
        <span class="hint">Not saved yet.</span>
      </div>
    {/if}
  </Row>
  <Row {s} id="urls" title="Addresses" text="Type one of these in a browser to open the panel.">
    <ul>
      {#each urls as u (u.url)}
        <li>
          <code>{u.url}</code>
          <button class="btn" type="button" aria-label="Copy {u.url}" onclick={() => copy(u.url)}>Copy</button>
          {#if u.note}<span class="hint">{u.note}</span>{/if}
        </li>
      {/each}
    </ul>
  </Row>
  <Row {s} id="port" title="Port" text={v.portFlag ? 'The number at the end of the address. Set by --listen when MacHarbor was started, so it cannot be changed here.' : 'The number at the end of the address. Leave it unless another program needs it.'}>
    <form onsubmit={savePort}>
      <div class="field">
        <label for="set-port">Port number</label>
        <input id="set-port" class="input" inputmode="numeric" autocomplete="off" value={portText} disabled={v.portFlag} oninput={(e) => ((port = e.currentTarget.value), (wrong = ''))} aria-invalid={wrong ? 'true' : undefined} aria-describedby={wrong ? 'set-port-err' : undefined} />
        <FieldError id="set-port-err" text={wrong} />
      </div>
      {#if portText.trim() !== String(v.port)}
        <div class="savebar">
          <button class="btn btn-primary" type="submit">Save</button>
          <button class="btn" type="button" onclick={() => ((port = null), (wrong = ''))}>Cancel</button>
          <span class="hint">Not saved yet. Saving restarts MacHarbor.</span>
        </div>
      {/if}
    </form>
  </Row>
  <Row {s} id="cert" title="Certificate" text="Encrypts the connection to the panel. Valid until {expires}. MacHarbor makes a new one by itself before that.">
    {#snippet control()}<button class="btn" type="button" onclick={() => question('cert')}>Make a new one</button>{/snippet}
  </Row>
</section>

{#snippet failure()}{#if error}<p class="alert" role="alert">{error}</p>{/if}{/snippet}
{#if ask === 'tailscale'}
  <Dialog title="You will lose this connection" locked={busy} onclose={() => (ask = '')}>
    <p class="banner"><span><strong>You are connected over Tailscale right now.</strong> After saving, this page stops working.</span></p>
    <p>You can get back in only from your home network{#if home}, at <code>{home}</code>{/if}.</p>
    {@render failure()}
    {#snippet buttons()}
      <!-- svelte-ignore a11y_autofocus -->
      <button class="btn" type="button" autofocus disabled={busy} onclick={() => (ask = '')}>Keep Tailscale on</button>
      <button class="btn btn-primary" type="button" disabled={busy} onclick={() => go(() => api.saveSettings({ allowTailscale: false }))}>Turn off and disconnect me</button>
    {/snippet}
  </Dialog>
{:else if ask === 'port'}
  <Dialog title="Move the panel to port {portText.trim()}?" locked={busy} onclose={() => (ask = '')}>
    <p class="banner"><span><strong>The address changes.</strong> Old bookmarks stop working. The new address is <code>{newAddress(location, portText.trim())}</code>.</span></p>
    <p>MacHarbor restarts. It takes a few seconds and you log in again.</p>
    {@render failure()}
    {#snippet buttons()}
      <button class="btn" type="button" disabled={busy} onclick={() => (ask = '')}>Cancel</button>
      <button class="btn btn-primary" type="button" disabled={busy} onclick={() => go(() => api.movePanel(Number(portText.trim())))}>Save and restart</button>
    {/snippet}
  </Dialog>
{:else if ask === 'cert'}
  <Dialog title="Make a new certificate?" locked={busy} onclose={() => (ask = '')}>
    <p class="banner"><span><strong>Every browser will warn you once again</strong> and you have to accept the new certificate.</span></p>
    {@render failure()}
    {#snippet buttons()}
      <button class="btn" type="button" disabled={busy} onclick={() => (ask = '')}>Cancel</button>
      <button class="btn btn-primary" type="button" disabled={busy} onclick={() => go(api.newCertificate)}>Make a new one</button>
    {/snippet}
  </Dialog>
{/if}

{#if over === 'tailscale'}
  <Dialog title="Tailscale access is off" locked>
    <p>This page does not work any more. In your home network, open <code>{home}</code>.</p>
    {#snippet buttons()}{/snippet}
  </Dialog>
{:else if over === 'port'}
  <Dialog title="MacHarbor moves to port {portText.trim()}" locked>
    <p>Wait a few seconds, then open the new address and log in. The browser warns about the certificate there once more.</p>
    {#snippet buttons()}<a class="btn btn-primary" href={newAddress(location, portText.trim())}>Open {newAddress(location, portText.trim())}</a>{/snippet}
  </Dialog>
{:else if over === 'cert'}
  <Dialog title="The new certificate is in place" locked>
    <p>Load the page again and accept the new certificate when the browser warns you.</p>
    {#snippet buttons()}<button class="btn btn-primary" type="button" onclick={() => location.reload()}>Load the page again</button>{/snippet}
  </Dialog>
{/if}

<style>
  .choice {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 28px;
    cursor: pointer;
  }
  .choice input {
    margin: 0;
    accent-color: var(--accent);
  }
  ul {
    display: grid;
    gap: 4px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
  }
  li code {
    min-width: 240px;
    overflow-wrap: anywhere;
  }
  form {
    display: grid;
    gap: 12px;
  }
  .field {
    max-width: 320px;
  }
  @media (max-width: 720px) {
    .choice {
      min-height: 44px;
    }
    li code {
      flex: 1;
      min-width: 0;
    }
    li .hint {
      width: 100%;
    }
  }
</style>

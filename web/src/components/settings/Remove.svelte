<script>
  import { api } from '../../lib/api.js';
  import Dialog from '../Dialog.svelte';
  import FieldError from '../FieldError.svelte';
  import Row from './Row.svelte';

  let { s } = $props();
  let ask = $state(''); // setup or remove
  let typed = $state('');
  let wrong = $state('');
  let error = $state('');
  let busy = $state(false);
  let removed = $state(false);

  function question(name) {
    typed = wrong = error = '';
    ask = name;
  }

  async function run(change, then) {
    if (busy) return;
    busy = true;
    error = '';
    try {
      await change();
      then();
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  function remove(e) {
    e.preventDefault();
    if (typed.trim().toLowerCase() !== 'remove') {
      wrong = 'Type the word remove, then press the button again.';
      document.getElementById('set-remove')?.focus();
      return;
    }
    run(api.removePanel, () => {
      ask = '';
      removed = true;
    });
  }
</script>

<section class="group">
  <h2>Start over or remove</h2>
  <Row {s} id="setup" title="Run the setup again" text="Shows the first-run steps again. Your account, apps and backups stay.">
    {#snippet control()}<button class="btn" type="button" onclick={() => question('setup')}>Run setup again</button>{/snippet}
  </Row>
  <Row {s} id="remove" title="Remove MacHarbor from this Mac" text="The panel stops and no longer starts. Your apps and backups stay.">
    {#snippet control()}<button class="btn remove" type="button" onclick={() => question('remove')}>Remove MacHarbor</button>{/snippet}
  </Row>
</section>

{#if ask === 'setup'}
  <Dialog title="Run the setup again?" locked={busy} onclose={() => (ask = '')}>
    <p>You go through the steps after the account again, and the panel comes back at the end of them. Nothing is deleted, and each change waits for your yes.</p>
    {#if error}<p class="alert" role="alert">{error}</p>{/if}
    {#snippet buttons()}
      <button class="btn" type="button" disabled={busy} onclick={() => (ask = '')}>Cancel</button>
      <button class="btn btn-primary" type="button" disabled={busy} onclick={() => run(api.setupAgain, () => location.assign('/'))}>Open the setup</button>
    {/snippet}
  </Dialog>
{:else if ask === 'remove'}
  <Dialog title="Remove MacHarbor from this Mac?" danger locked={busy} onclose={() => (ask = '')}>
    <p class="banner"><span><strong>This page stops working</strong> and you cannot undo this from the browser.</span></p>
    <div>
      <p><strong>Stays on the Mac:</strong></p>
      <ul>
        <li>your containers and machines, still running; virtual machines no longer start by themselves after a restart</li>
        <li>your backups; the daily ones end</li>
        <li>OrbStack, Tailscale and other programs</li>
        <li>the server settings of the Mac; to undo them, use Server first</li>
        <li>the files of MacHarbor, because disks of virtual machines and Compose files are among them</li>
      </ul>
    </div>
    <form id="set-remove-form" class="field" onsubmit={remove}>
      <label for="set-remove">Type remove to confirm</label>
      <input id="set-remove" class="input" autocomplete="off" autocapitalize="off" spellcheck="false" bind:value={typed} oninput={() => (wrong = '')} aria-invalid={wrong ? 'true' : undefined} aria-describedby={wrong ? 'set-remove-err' : undefined} />
      <FieldError id="set-remove-err" text={wrong} />
    </form>
    {#if error}<p class="alert" role="alert">{error}</p>{/if}
    {#snippet buttons()}
      <button class="btn" type="button" disabled={busy} onclick={() => (ask = '')}>Cancel</button>
      <button class="btn btn-danger" type="submit" form="set-remove-form" disabled={busy}>Remove MacHarbor</button>
    {/snippet}
  </Dialog>
{/if}

{#if removed}
  <Dialog title="MacHarbor has stopped" locked>
    <p>It does not start at login any more. You can close this page.</p>
    <p>Its files are still on the Mac. When you do not need them, delete them there:</p>
    <ul>
      <li>the program: <code>{s.view.program}</code></li>
      <li>its data, with the disks of virtual machines: <code>{s.view.dataDir}</code></li>
    </ul>
    {#snippet buttons()}{/snippet}
  </Dialog>
{/if}

<style>
  .remove {
    color: var(--danger);
  }
  ul {
    margin: 4px 0 0;
    padding-left: 20px;
  }
  code {
    overflow-wrap: anywhere;
  }
</style>

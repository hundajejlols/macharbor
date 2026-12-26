<script>
  import { api } from '../../lib/api.js';
  import { idleOptions } from '../../lib/settings.js';
  import Dialog from '../Dialog.svelte';
  import FieldError from '../FieldError.svelte';
  import Row from './Row.svelte';

  let { s } = $props();
  let removing = $state(null); // a saved login
  let password = $state('');
  let error = $state('');
  let busy = $state(false);

  const KIND = { container: 'container', compose: 'Compose project', machine: 'Linux machine', vm: 'virtual machine' };

  function ask(login) {
    removing = login;
    password = error = '';
  }

  async function remove(e) {
    e.preventDefault();
    if (busy) return;
    busy = true;
    error = '';
    try {
      await api.removeSavedLogin(removing.key, password);
      removing = null;
      s.mark('logins');
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
      s.load();
    }
  }
</script>

<section class="group">
  <h2>Consoles</h2>
  <Row {s} id="idle" title="Close an unused console" text={s.view.consoleIdleFlag ? 'Set by --console-idle when MacHarbor was started, so it cannot be changed here.' : 'A console is the terminal window into an app or this Mac.'}>
    {#snippet control()}
      <select class="input" aria-label="Close an unused console after" disabled={s.busy || s.view.consoleIdleFlag} value={s.view.consoleIdleMinutes} onchange={(e) => s.save('idle', { consoleIdleMinutes: Number(e.currentTarget.value) })}>
        {#each idleOptions(s.view.consoleIdleMinutes) as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
      </select>
    {/snippet}
  </Row>
  <Row {s} id="logins" title="Saved console logins" text="What a console asks for before it opens. To change one, open the page of the app.">
    {#if s.view.consoleLogins.length}
      <ul>
        {#each s.view.consoleLogins as l (l.key)}
          <li>
            <span><strong>{l.name}</strong>, {KIND[l.kind] ?? l.kind}, user {l.user}</span>
            <button class="btn" type="button" aria-label="Remove the login of {l.name}" onclick={() => ask(l)}>Remove</button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="hint">No saved logins.</p>
    {/if}
  </Row>
</section>

{#if removing}
  <Dialog title="Remove the login of {removing.name}?" onclose={() => (removing = null)}>
    <p>The console then needs a new login before it opens again.</p>
    <form id="rm-login" onsubmit={remove}>
      <div class="field">
        <label for="rm-login-pass">Password of this panel</label>
        <input id="rm-login-pass" class="input" type="password" autocomplete="current-password" bind:value={password} disabled={busy} aria-invalid={error ? 'true' : undefined} aria-describedby={error ? 'rm-login-err' : undefined} />
        {#if error}<FieldError id="rm-login-err" text={error} />{/if}
      </div>
    </form>
    {#snippet buttons()}
      <button class="btn" type="button" onclick={() => (removing = null)}>Cancel</button>
      <button class="btn btn-danger" type="submit" form="rm-login" disabled={busy || !password}>Remove</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  ul {
    width: 100%;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  li {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 4px 0;
    border-top: 1px solid var(--box-head-border);
  }
  li span {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>

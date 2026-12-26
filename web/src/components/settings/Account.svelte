<script>
  import { tick } from 'svelte';
  import { api } from '../../lib/api.js';
  import { LIFETIMES, passwordError } from '../../lib/settings.js';
  import { passwordStrength } from '../../lib/setup.js';
  import Dialog from '../Dialog.svelte';
  import FieldError from '../FieldError.svelte';
  import Row from './Row.svelte';

  // onrename: gets the new username.
  let { s, username, onrename } = $props();

  let open = $state(''); // name or password: the form that is shown
  let name = $state('');
  let current = $state('');
  let password = $state('');
  let repeat = $state('');
  let wrong = $state(null); // { field, text }
  let busy = $state(false);
  let asking = $state(false);

  const strength = $derived(passwordStrength(password));

  function show(form) {
    open = form;
    name = username;
    current = password = repeat = '';
    wrong = null;
    if (form) focus(form === 'name' ? 'name' : 'current');
  }

  async function focus(field) {
    await tick();
    document.getElementById(`set-${field}`)?.focus();
  }

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    if (open === 'password') wrong = passwordError({ current, password, repeat });
    else if (!name.trim()) wrong = { field: 'name', text: 'The username cannot be empty.' };
    else wrong = current ? null : { field: 'current', text: 'Type your current password.' };
    if (wrong) return focus(wrong.field);

    const form = open;
    busy = true;
    try {
      await api.changeAccount(form === 'name' ? { current, username: name } : { current, password });
    } catch (e) {
      if (e.status === 403) wrong = { field: 'current', text: 'That is not the current password. Try again.' };
      else wrong = { field: form === 'name' ? 'name' : 'password', text: e.message };
      return focus(wrong.field);
    } finally {
      busy = false;
    }
    if (form === 'name') onrename(name.trim());
    show('');
    s.mark(form);
    s.load();
  }
</script>

{#snippet field(id, label, value, set, props = {})}
  <div class="field">
    <label for="set-{id}">{label}</label>
    <input id="set-{id}" class="input" {value} oninput={(e) => set(e.currentTarget.value)} disabled={busy} aria-invalid={wrong?.field === id ? 'true' : undefined} aria-describedby={wrong?.field === id ? `set-${id}-err` : undefined} {...props} />
    {#if wrong?.field === id}<FieldError id="set-{id}-err" text={wrong.text} />{/if}
  </div>
{/snippet}
{#snippet currentField()}
  {@render field('current', 'Current password', current, (v) => (current = v), { type: 'password', autocomplete: 'current-password' })}
{/snippet}
{#snippet save(text)}
  <p class="hint">Saving logs out your other devices.</p>
  <div class="savebar">
    <button class="btn btn-primary" type="submit" disabled={busy}>{text}</button>
    <button class="btn" type="button" disabled={busy} onclick={() => show('')}>Cancel</button>
  </div>
{/snippet}

<section class="group">
  <h2>Account</h2>
  <Row {s} id="name" title="Username" text="You log in as {username}.">
    {#snippet control()}{#if open !== 'name'}<button class="btn" type="button" onclick={() => show('name')}>Change username</button>{/if}{/snippet}
    {#if open === 'name'}
      <form onsubmit={submit}>
        {@render field('name', 'New username', name, (v) => (name = v), { autocomplete: 'username', autocapitalize: 'off', spellcheck: false })}
        {@render currentField()}
        {@render save('Save')}
      </form>
    {/if}
  </Row>
  <Row {s} id="password" title="Password" text="The password of this panel. It is not your Mac password.">
    {#snippet control()}{#if open !== 'password'}<button class="btn" type="button" onclick={() => show('password')}>Change password</button>{/if}{/snippet}
    {#if open === 'password'}
      <form onsubmit={submit}>
        <input type="text" class="sr-only" tabindex="-1" aria-hidden="true" autocomplete="username" value={username} readonly />
        {@render currentField()}
        <div>
          {@render field('password', 'New password, at least 10 characters', password, (v) => (password = v), { type: 'password', autocomplete: 'new-password' })}
          {#if password}<p class="hint" role="status">{strength.text}</p>{/if}
        </div>
        {@render field('repeat', 'New password again', repeat, (v) => (repeat = v), { type: 'password', autocomplete: 'new-password' })}
        {@render save('Save new password')}
      </form>
    {/if}
  </Row>
  <Row {s} id="lifetime" title="Stay logged in" text="How long a login lasts after you last used the panel. When MacHarbor restarts, you always log in again.">
    {#snippet control()}
      <select class="input" aria-label="Stay logged in" disabled={s.busy} value={s.view.sessionHours} onchange={(e) => s.save('lifetime', { sessionHours: Number(e.currentTarget.value) })}>
        {#each LIFETIMES as l (l.value)}<option value={l.value}>{l.label}</option>{/each}
      </select>
    {/snippet}
  </Row>
  <Row {s} id="devices" title="Other devices" text={s.view.otherSessions === 0 ? 'Only this device is logged in.' : s.view.otherSessions === 1 ? '1 other device or browser is logged in.' : `${s.view.otherSessions} other devices or browsers are logged in.`}>
    {#snippet control()}{#if s.view.otherSessions}<button class="btn" type="button" disabled={s.busy} onclick={() => (asking = true)}>Log them out</button>{/if}{/snippet}
  </Row>
</section>

{#if asking}
  <Dialog title="Log out the other devices?" onclose={() => (asking = false)}>
    <p>They have to type the password again. This device stays logged in.</p>
    {#snippet buttons()}
      <button class="btn" type="button" onclick={() => (asking = false)}>Cancel</button>
      <button class="btn btn-primary" type="button" onclick={() => ((asking = false), s.run('devices', api.logoutOthers))}>Log them out</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  form {
    display: grid;
    gap: 12px;
    width: 100%;
    max-width: 320px;
  }
  .hint {
    margin-top: 4px;
  }
  @media (max-width: 720px) {
    form {
      max-width: none;
    }
  }
</style>

<script>
  // Console login group shared by the create forms and the console dialog.
  // The password lives only in these bound values; it is never stored or logged.
  import { consoleLoginError } from '../lib/forms.js';
  import FieldError from './FieldError.svelte';

  let { user = $bindable(''), password = $bindable(''), repeat = $bindable(''), prefix = 'cl', disabled = false, optional = false, guest = false, errors = {} } = $props();
  // optional: the form around it has the heading, and checks the fields: errors
  // maps the id of a field to its message.
  // guest: the login of the system itself, not only of its console.
  let touched = $state(false);
  const invalid = (field) => (errors[`${prefix}-${field}`] ? { 'aria-invalid': 'true', 'aria-describedby': `${prefix}-${field}-e` } : {});
  const message = $derived(touched && !optional ? consoleLoginError({ user, password, repeat }) : '');
</script>

<fieldset class="login" {disabled}>
  <legend class:sr-only={optional}>{guest ? 'User and password' : 'Console login'}</legend>
  <div class="grid">
    <div class="field">
      <label for="{prefix}-user">{guest ? 'User' : 'Console user'}</label>
      <input id="{prefix}-user" class="input mono" {...invalid('user')} bind:value={user} oninput={() => (touched = true)} required={!optional} placeholder="admin" autocomplete="off" autocapitalize="off" spellcheck="false" />
      <FieldError id="{prefix}-user-e" text={errors[`${prefix}-user`]} />
    </div>
    <div class="field">
      <label for="{prefix}-pass">{guest ? 'Password' : 'Console password'}</label>
      <input id="{prefix}-pass" class="input" type="password" {...invalid('pass')} bind:value={password} oninput={() => (touched = true)} required={!optional} autocomplete="new-password" />
      <FieldError id="{prefix}-pass-e" text={errors[`${prefix}-pass`]} />
    </div>
    <div class="field">
      <label for="{prefix}-repeat">Repeat password</label>
      <input id="{prefix}-repeat" class="input" type="password" {...invalid('repeat')} bind:value={repeat} oninput={() => (touched = true)} required={!optional} autocomplete="new-password" />
      <FieldError id="{prefix}-repeat-e" text={errors[`${prefix}-repeat`]} />
    </div>
  </div>
  {#if !optional}<p class="hint">Used to log in to this object's console.</p>{/if}
  {#if message}<p class="alert" role="alert">{message}</p>{/if}
</fieldset>

<style>
  .login {
    display: grid;
    gap: var(--sp-3);
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  legend {
    padding: 0;
    margin-bottom: var(--sp-2);
    font-weight: 600;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: var(--sp-4);
    align-items: start;
  }
  @media (max-width: 640px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>

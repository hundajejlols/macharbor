<script>
  // Console login group shared by the create forms and the console dialog.
  // The password lives only in these bound values; it is never stored or logged.
  import { consoleLoginError } from '../lib/forms.js';

  let { user = $bindable(''), password = $bindable(''), repeat = $bindable(''), prefix = 'cl', disabled = false } = $props();
  let touched = $state(false);
  const message = $derived(touched ? consoleLoginError({ user, password, repeat }) : '');
</script>

<fieldset class="login" {disabled}>
  <legend>Console login</legend>
  <div class="grid">
    <div class="field">
      <label for="{prefix}-user">Console user</label>
      <input id="{prefix}-user" class="input mono" bind:value={user} oninput={() => (touched = true)} required placeholder="admin" autocomplete="off" autocapitalize="off" spellcheck="false" />
    </div>
    <div class="field">
      <label for="{prefix}-pass">Console password</label>
      <input id="{prefix}-pass" class="input" type="password" bind:value={password} oninput={() => (touched = true)} required autocomplete="new-password" />
    </div>
    <div class="field">
      <label for="{prefix}-repeat">Repeat password</label>
      <input id="{prefix}-repeat" class="input" type="password" bind:value={repeat} oninput={() => (touched = true)} required autocomplete="new-password" />
    </div>
  </div>
  <p class="hint">Used to log in to this object's console.</p>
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
  }
  @media (max-width: 640px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>

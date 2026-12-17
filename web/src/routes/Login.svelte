<script>
  import { api } from '../lib/api.js';
  import { updatedTo } from '../lib/update.js';

  let { onlogin, expired = false } = $props();
  let username = $state('');
  let password = $state('');
  let busy = $state(false);
  let error = $state('');
  const updated = updatedTo();

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    busy = true;
    error = '';
    try {
      await api.login(username.trim(), password);
      password = '';
      onlogin(username.trim());
    } catch (err) {
      error = err.message;
      password = '';
    } finally {
      busy = false;
    }
  }
</script>

<main class="wrap">
  <form class="box" onsubmit={submit} aria-labelledby="login-title">
    <div class="hd">
      <span class="mark" aria-hidden="true"></span>
      <h1 id="login-title">MacHarbor</h1>
    </div>
    <div class="bd">
      <p class="sub">Log in to the server panel</p>

      {#if updated && !error}<p class="banner" role="status">MacHarbor was updated to {updated}. Please sign in again.</p>
      {:else if expired && !error}<p class="banner" role="status">Your session has expired. Please log in again.</p>{/if}

      <div class="field">
        <label for="login-user">Username</label>
        <!-- svelte-ignore a11y_autofocus -->
        <input id="login-user" class="input" bind:value={username} autocomplete="username" autocapitalize="off" spellcheck="false" required autofocus disabled={busy} />
      </div>
      <div class="field">
        <label for="login-pass">Password</label>
        <input id="login-pass" class="input" type="password" bind:value={password} autocomplete="current-password" required disabled={busy} aria-invalid={error ? 'true' : undefined} aria-describedby={error ? 'login-err' : undefined} />
      </div>

      {#if error}<p id="login-err" class="alert" role="alert">{error}</p>{/if}

      <button class="btn btn-primary submit" type="submit" disabled={busy || !username || !password}>
        {#if busy}<span class="spinner" aria-hidden="true"></span>Logging in…{:else}Log in{/if}
      </button>
    </div>
  </form>
</main>

<style>
  .wrap {
    min-height: 100vh;
    min-height: 100dvh;
    display: grid;
    place-items: center;
    padding: var(--sp-4);
    background: var(--bg);
  }
  /* A panel box (as Box.svelte) with the logo in its header */
  .box {
    width: min(22rem, 100%);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow);
  }
  .hd {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    padding: 8px 12px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  .mark {
    flex: none;
    width: 22px;
    height: 22px;
    border-radius: 5px;
    background: linear-gradient(135deg, var(--brand), var(--brand-2));
  }
  h1 {
    font-size: 15px;
    font-weight: 700;
    letter-spacing: 0;
  }
  .bd {
    display: grid;
    gap: var(--sp-3);
    padding: 14px 12px 12px;
  }
  .sub {
    color: var(--text-2);
    font-size: 12.5px;
  }
  .submit {
    width: 100%;
    margin-top: var(--sp-1);
  }
</style>

<script>
  import Logo from '../components/Logo.svelte';
  // First-run setup. The account is saved at once; the other steps belong to
  // the logged-in panel, so after a reload the user logs in and goes on.
  import { tick, untrack } from 'svelte';
  import { api } from '../lib/api.js';
  import { accountError, codeFromHash, engineView, panelURLs, passwordStrength, waitForPanel } from '../lib/setup.js';

  // account: who is logged in, '' before the first step.
  let { account, onready } = $props();

  const steps = ['Account', 'OrbStack', 'Access', 'Start'];
  const RECHECK_MS = 4000;

  // The code leaves the address bar at once, so it is not kept in the history.
  let code = $state(codeFromHash(location.hash));
  if (location.hash) history.replaceState(null, '', location.pathname);

  let codeOk = $state(false);
  let info = $state(null); // answer of GET /api/first-run
  let step = $state(0); // 0..3, then 4 = done
  let error = $state('');
  let notice = $state(''); // while the server starts
  let busy = $state(false);
  let username = $state('admin');
  let password = $state('');
  let repeat = $state('');
  let tailscale = $state(false);
  let autostart = $state(true);
  let panel = $state('waiting'); // waiting | ready | silent | away
  let heading = $state(null);

  const strength = $derived(passwordStrength(password));
  const engine = $derived(engineView(info?.engine));
  const hasTailscale = $derived(Boolean(info?.urls.some((u) => u.tailscale)));

  async function checkCode() {
    busy = true;
    error = '';
    try {
      await api.setup(code);
      codeOk = true;
    } catch (e) {
      error = e.status === 403 ? 'This setup code is not valid. Copy the link from the terminal again.' : e.message;
    } finally {
      busy = false;
    }
  }

  async function createAccount() {
    busy = true;
    error = '';
    try {
      await api.createAccount(code, { username: username.trim(), password });
      notice = 'Your account is ready. Starting MacHarbor…';
    } catch (e) {
      error = e.message;
      busy = false;
      return;
    }
    // The account exists. Whatever happens now, the app finds out how to go on:
    // the next step, the login screen, or an error with "Try again".
    try {
      if (await waitForPanel(() => api.me())) await api.login(username.trim(), password);
    } catch {
      // the user logs in by hand
    }
    onready();
  }

  // The steps after the account.
  async function loadSteps() {
    error = '';
    try {
      info = await api.firstRun();
      tailscale = info.tailscaleFlag ?? info.allowTailscale;
      await go(1);
    } catch (e) {
      stepError(e);
    }
  }

  // The session ended (401) or another tab finished the setup (409).
  function stepError(e) {
    if (e.status === 401 || e.status === 409) onready();
    else error = e.message;
  }

  if (untrack(() => account)) loadSteps();
  else if (code) checkCode();

  // OrbStack may be installed or started while its step is open.
  $effect(() => {
    if (step !== 1 || engine.ok) return;
    let stopped = false;
    let timer;
    const check = async () => {
      try {
        const next = await api.firstRun();
        if (!stopped) info = next;
      } catch (e) {
        // the next round tries again, but not without a session or
        // after another tab finished the setup
        if (!stopped && (e.status === 401 || e.status === 409)) return onready();
      }
      if (!stopped) timer = setTimeout(check, RECHECK_MS);
    };
    timer = setTimeout(check, RECHECK_MS);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  async function go(to) {
    error = '';
    step = to;
    await tick();
    heading?.focus();
  }

  function next(e) {
    e.preventDefault();
    if (busy) return;
    if (account && !info) {
      loadSteps();
    } else if (step === 0 && !codeOk) {
      code = code.trim();
      checkCode();
    } else if (step === 0) {
      error = accountError({ username, password, repeat });
      if (!error) createAccount();
    } else if (step < 3) go(step + 1);
    else finish();
  }

  async function finish() {
    busy = true;
    error = '';
    try {
      await api.finishFirstRun({ allowTailscale: tailscale, autostart });
    } catch (e) {
      stepError(e);
      return;
    } finally {
      busy = false;
    }
    await go(4);
    if (info.viaTailscale && !tailscale) {
      panel = 'away'; // this device has just lost access
      return;
    }
    // With the start at login another server takes over, and it wants a login.
    const fresh = autostart && !info.managed;
    panel = (await waitForPanel(() => api.me(), { fresh })) ? 'ready' : 'silent';
  }
</script>

<main class="wrap">
  <form class="box" onsubmit={next} aria-labelledby="setup-title" novalidate>
    <div class="hd">
      <Logo size={32} />
      <h1 id="setup-title">Welcome to MacHarbor</h1>
    </div>

    {#if info || codeOk}
      <ol class="steps" aria-label="Setup steps">
        {#each steps as name, i (name)}
          <li class:now={i === step} class:past={i < step} aria-current={i === step ? 'step' : undefined}>
            <span class="n" aria-hidden="true">{i < step ? '✓' : i + 1}</span>{name}
          </li>
        {/each}
      </ol>
    {/if}

    <div class="bd">
      {#if account && !info}
        <p class="sub" role="status">{error ? 'The setup could not be loaded.' : 'Loading the setup…'}</p>
      {:else if step === 0 && !codeOk}
        <h2>Setup code</h2>
        <p class="sub">MacHarbor is running but not set up yet. Open the link that it printed in the terminal, or enter the code from the end of that link.</p>
        <div class="field">
          <label for="setup-code">Code</label>
          <input id="setup-code" class="input" bind:value={code} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="xxxx-xxxx-xxxx-xxxx" disabled={busy} />
        </div>
      {:else if step === 0}
        <h2 tabindex="-1" bind:this={heading}>Create your account</h2>
        <p class="sub">You log in to the panel with it. It can do everything your Mac user can, so pick a strong password.</p>
        <div class="field">
          <label for="setup-user">Username</label>
          <input id="setup-user" class="input" bind:value={username} autocomplete="username" autocapitalize="off" spellcheck="false" />
        </div>
        <div class="field">
          <label for="setup-pass">Password</label>
          <input id="setup-pass" class="input" type="password" bind:value={password} autocomplete="new-password" aria-describedby="setup-pass-hint" />
          <div class="meter l{strength.level}" aria-hidden="true"><i></i><i></i><i></i></div>
          <span id="setup-pass-hint" class="hint">{strength.text}</span>
        </div>
        <div class="field">
          <label for="setup-repeat">Repeat password</label>
          <input id="setup-repeat" class="input" type="password" bind:value={repeat} autocomplete="new-password" />
        </div>
        {#if notice}<p class="hint" role="status">{notice}</p>{/if}
      {:else if step === 1}
        <h2 tabindex="-1" bind:this={heading}>OrbStack</h2>
        <p class="sub">MacHarbor runs containers and Linux machines with the OrbStack app.</p>
        <p class="state" class:ok={engine.ok} role="status">
          {#if engine.ok}<span aria-hidden="true">✓</span>{:else}<span class="spinner" aria-hidden="true"></span>{/if}
          {engine.text}
        </p>
        {#if !engine.ok}
          {#if engine.download}
            <p><a href="https://orbstack.dev/download" target="_blank" rel="noreferrer">Download OrbStack</a>, install it on the Mac that runs MacHarbor and open it once.</p>
          {:else}
            <p>Open the OrbStack app on the Mac that runs MacHarbor and finish its own first steps.</p>
          {/if}
          <p class="hint">This page checks again by itself. You can also continue and do it later.</p>
        {/if}
      {:else if step === 2}
        <h2 tabindex="-1" bind:this={heading}>Who can reach the panel?</h2>
        <fieldset disabled={info.tailscaleFlag !== null}>
          <legend class="sr-only">Access</legend>
          <label class="opt">
            <input type="radio" name="access" bind:group={tailscale} value={false} />
            <span><strong>Home network only</strong><small>Devices in the same network as this Mac.</small></span>
          </label>
          <label class="opt">
            <input type="radio" name="access" bind:group={tailscale} value={true} />
            <span><strong>Home network and Tailscale</strong><small>Also your own devices when you are away, through the Tailscale VPN.</small></span>
          </label>
        </fieldset>
        {#if info.tailscaleFlag !== null}
          <p class="hint">Set by the <code>--allow-tailscale</code> option in the start command.</p>
        {:else if info.viaTailscale && !tailscale}
          <p class="banner">You are connected over Tailscale now. With this choice you lose access from here.</p>
        {:else if tailscale && !hasTailscale}
          <p class="hint">Tailscale is not running on this Mac. The panel accepts it as soon as it is.</p>
        {/if}
      {:else if step === 3}
        <h2 tabindex="-1" bind:this={heading}>Keep it running</h2>
        {#if info.managed}
          <p>MacHarbor already starts by itself when you log in to this Mac.</p>
        {:else}
          <label class="opt">
            <input type="checkbox" bind:checked={autostart} />
            <span><strong>Start MacHarbor when I log in to this Mac</strong><small>It then runs in the background and you can close the terminal.</small></span>
          </label>
          {#if !autostart}<p class="hint">MacHarbor stops when you close the terminal window.</p>{/if}
        {/if}
      {:else}
        <h2 tabindex="-1" bind:this={heading}>MacHarbor is ready</h2>
        <p class="sub">Open the panel at any of these addresses. Your username is <strong>{account}</strong>.</p>
        <ul class="urls">
          {#each panelURLs(info.urls, tailscale) as u (u.url)}
            <li><a href={u.url}>{u.url}</a>{#if u.note}<small>{u.note}</small>{/if}</li>
          {/each}
        </ul>
        {#if panel === 'away'}
          <p class="banner" role="status">Tailscale access is off now, so the panel does not open from here. Use a device in your home network.</p>
        {/if}
        {#if panel === 'silent'}
          <p class="alert" role="alert">The panel does not answer at this address yet. See the messages in the terminal, or try one of the addresses above.</p>
        {/if}
      {/if}

      {#if error}<p class="alert" role="alert">{error}</p>{/if}

      <div class="footer">
        {#if step > 1 && step < 4}<button class="btn" type="button" disabled={busy} onclick={() => go(step - 1)}>Back</button>{/if}
        {#if step === 4 && panel === 'away'}
          <!-- nothing to open from here -->
        {:else if step === 4}
          <button class="btn btn-primary" type="button" disabled={panel === 'waiting'} onclick={onready}>
            {#if panel === 'waiting'}<span class="spinner" aria-hidden="true"></span>Starting…{:else}Open panel{/if}
          </button>
        {:else}
          <button class="btn btn-primary" type="submit" disabled={busy || (!account && !codeOk && step === 0 && !code.trim())}>
            {#if busy}<span class="spinner" aria-hidden="true"></span>{/if}
            {#if account && !info}Try again{:else if step === 0 && codeOk}Create account{:else if step === 3}Finish{:else if step === 1 && !engine.ok}Continue without OrbStack{:else}Next{/if}
          </button>
        {/if}
      </div>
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
  /* The same panel box as the login screen, wider */
  .box {
    width: min(31rem, 100%);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .hd {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    padding: 24px 24px 0;
  }
  h1 {
    font-size: 20px;
    font-weight: 600;
  }
  h2 {
    font-size: 15px;
    font-weight: 600;
  }
  h2:focus {
    outline: none;
  }
  .steps {
    display: flex;
    gap: var(--sp-2);
    margin: 0;
    padding: 16px 24px;
    list-style: none;
    border-bottom: 1px solid var(--box-head-border);
    font-size: 12.5px;
    color: var(--text-3);
  }
  .steps li {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  @media (max-width: 480px) {
    .steps li {
      flex-direction: column;
    }
  }
  .n {
    display: inline-grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border: 1px solid var(--border-strong);
    border-radius: 50%;
    font-size: 11px;
  }
  .steps .now {
    color: var(--text);
    font-weight: 600;
  }
  .now .n,
  .past .n {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-text);
  }
  .bd {
    display: grid;
    gap: var(--sp-3);
    padding: 16px 24px 24px;
  }
  .sub {
    color: var(--text-2);
    font-size: 12.5px;
  }
  .meter {
    display: flex;
    gap: 4px;
  }
  .meter i {
    flex: 1;
    height: 4px;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .meter.l1 i:first-child {
    background: var(--state-warn);
  }
  .meter.l2 i:nth-child(-n + 2) {
    background: var(--accent);
  }
  .meter.l3 i {
    background: var(--state-running);
  }
  .state {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    padding: var(--sp-3);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    font-weight: 600;
  }
  .state.ok {
    border-color: var(--accent);
  }
  fieldset {
    display: grid;
    gap: var(--sp-2);
    margin: 0;
    padding: 0;
    border: 0;
  }
  .opt {
    display: flex;
    gap: var(--sp-3);
    align-items: flex-start;
    padding: var(--sp-3);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    cursor: pointer;
  }
  .opt:has(input:checked) {
    border-color: var(--accent);
  }
  .opt input {
    margin-top: 0.2rem;
    accent-color: var(--accent);
  }
  .opt small {
    display: block;
    margin-top: 2px;
    color: var(--text-2);
    font-size: 12px;
  }
  .urls {
    display: grid;
    gap: var(--sp-2);
    margin: 0;
    padding: 0;
    list-style: none;
    overflow-wrap: anywhere;
  }
  .urls small {
    margin-left: var(--sp-2);
    color: var(--text-3);
  }
  .footer {
    display: flex;
    justify-content: flex-end;
    gap: var(--sp-2);
    padding-top: var(--sp-3);
    border-top: 1px solid var(--box-head-border);
  }
</style>

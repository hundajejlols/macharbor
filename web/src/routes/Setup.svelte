<script>
  import Logo from '../components/Logo.svelte';
  // First-run setup. The account is saved at once; the other steps belong to
  // the logged-in panel, so after a reload the user logs in and goes on.
  import { onDestroy, tick, untrack } from 'svelte';
  import ServerSetup from '../components/ServerSetup.svelte';
  import Programs from '../components/Programs.svelte';
  import Waves from '../components/Waves.svelte';
  import { api } from '../lib/api.js';
  import { restartURL } from '../lib/restart.js';
  import { navigate } from '../lib/router.svelte.js';
  import { homebrewReady, stillInstalling } from '../lib/programs.js';
  import { accountError, codeFromHash, keepCode, panelURLs, passwordStrength, waitForPanel } from '../lib/setup.js';

  // account: who is logged in, '' before the first step.
  let { account, onready } = $props();

  const steps = ['Account', 'Server', 'Programs', 'Access', 'Start'];

  // The code leaves the address bar at once, so it is not kept in the history.
  let code = $state(keepCode(untrack(() => account) ? null : codeFromHash(location.hash)));
  if (location.hash) history.replaceState(null, '', location.pathname);

  let codeOk = $state(false);
  let info = $state(null); // answer of GET /api/first-run
  let programs = $state([]);
  let macPassword = $state(false);
  let handOver = $state('none');
  let step = $state(0); // 0..4, then 5 = done
  let error = $state('');
  let notice = $state(''); // while the server starts
  let busy = $state(false);
  let username = $state('admin');
  let password = $state('');
  let repeat = $state('');
  let tailscale = $state(false);
  let autostart = $state(true);
  let testing = $state(false); // the last step offers the restart test
  let mac = $state(null); // answer of GET /api/server, for the test
  let panel = $state('waiting'); // waiting | ready | silent | away
  let heading = $state(null);

  const strength = $derived(passwordStrength(password));
  const hasTailscale = $derived(Boolean(info?.urls.some((u) => u.tailscale)));

  async function checkCode() {
    busy = true;
    error = '';
    try {
      await api.setup(code);
      codeOk = true;
      keepCode(code);
    } catch (e) {
      if (e.status === 403) keepCode(null);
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
      keepCode(null);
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

  // Homebrew unlocks the other programs, so without it the step is only skipped.
  const brew = $derived(homebrewReady(programs));
  const running = $derived(stillInstalling(programs));
  const names = (list) => list.map((p) => p.name).join(', ');

  function stepFail(e) {
    if (e.status !== 401) return false;
    onready();
    return true;
  }

  let gone = false;
  onDestroy(() => (gone = true));

  // The last page has no list of programs that would keep this fresh.
  async function watchInstalls() {
    while (step === 5 && !gone) {
      try {
        ({ programs } = await api.programs());
        macPassword = (await api.server()).password;
      } catch (e) {
        if (e.status === 401) [programs, macPassword] = [[], false]; // the server has restarted, so all is done
      }
      if (!running.length && !macPassword) return;
      await new Promise((done) => setTimeout(done, 2000));
    }
  }

  async function leavePrograms() {
    try {
      info = await api.firstRun(); // Tailscale may have come, with its address
    } catch (e) {
      stepError(e);
      return;
    }
    go(3);
  }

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
      const wrong = accountError({ username, password, repeat });
      error = wrong?.text || '';
      if (wrong) document.getElementById(`setup-${wrong.field}`)?.focus();
      else createAccount();
    } else if (testing) finish(true);
    else if (step === 1) go(2);
    else if (step === 2) leavePrograms();
    else if (step < 4) go(step + 1);
    else if (canTest) offerTest();
    else finish();
  }

  // Without the start at login MacHarbor would not come back, and a device that
  // is about to lose its access could not see the result.
  const canTest = $derived((autostart || info?.managed) && !(info?.viaTailscale && !tailscale));

  async function offerTest() {
    busy = true;
    try {
      mac = await api.server();
    } catch (e) {
      stepError(e);
      return;
    } finally {
      busy = false;
    }
    testing = true;
    go(4);
  }

  async function finish(restart = false) {
    busy = true;
    error = '';
    let token;
    try {
      ({ handOver, restart: token } = await api.finishFirstRun({ allowTailscale: tailscale, autostart, restart }));
    } catch (e) {
      // Not now, because of a program that is being installed: the setup goes on.
      if (restart && e.status === 409 && (await api.firstRun().catch(() => null))) error = e.message;
      else stepError(e);
      return;
    } finally {
      busy = false;
    }
    if (restart) {
      navigate(restartURL(token), { replace: true });
      return;
    }
    testing = false;
    programs = [];
    await go(5);
    watchInstalls();
    if (info.viaTailscale && !tailscale) {
      panel = 'away'; // this device has just lost access
      return;
    }
    // With the start at login another server takes over, and it wants a login.
    panel = (await waitForPanel(() => api.me(), { fresh: handOver === 'now' })) ? 'ready' : 'silent';
  }
</script>

<main class="wrap">
  <form class="box" class:wide={step === 1 || step === 2} onsubmit={next} aria-labelledby="setup-title" novalidate>
    <div class="hd">
      <Logo size={32} />
      <h1 id="setup-title">Welcome to MacHarbor</h1>
    </div>

    {#if (info || codeOk) && step < 5}
      <ol class="steps" aria-label="Setup steps">
        {#each steps as name, i (name)}
          <li class:now={i === step} class:past={i < step} aria-current={i === step ? 'step' : undefined}>
            {name}{#if i < step}<span class="sr-only">, done</span>{/if}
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
        <ServerSetup onleave={() => go(2)} onfail={stepFail} />
      {:else if step === 2}
        <h2 tabindex="-1" bind:this={heading}>Get this Mac ready</h2>
        <p class="sub">{brew ? 'Take what you need, the rest can wait. You find this list later in the panel under Programs.' : 'Start with Homebrew. It then unlocks everything else. Take what you need, the rest can wait.'}</p>
        <Programs onlist={(l) => (programs = l)} onfail={stepFail} />
      {:else if step === 3}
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
      {:else if testing}
        <h2 tabindex="-1" bind:this={heading}>One last test: restart the Mac</h2>
        <p class="sub">We restart it and check what comes back by itself. About two minutes. Save your work in open programs first.</p>
        {#if mac?.fileVault}
          <p class="banner">FileVault is on: after the restart, you must unlock the disk before anything comes back.</p>
        {:else if !mac?.items.some((it) => it.id === 'auto' && ['set', 'done'].includes(it.state))}
          <p class="banner">Automatic login is off: after the restart, somebody has to log in on the Mac before anything comes back.</p>
        {/if}
      {:else if step === 4}
        <h2 tabindex="-1" bind:this={heading}>Keep it running</h2>
        {#if info.managed}
          <p>MacHarbor already starts by itself when you log in to this Mac.</p>
        {:else}
          <label class="opt">
            <input type="checkbox" bind:checked={autostart} />
            <span><strong>Start MacHarbor when I log in to this Mac</strong><small>It then runs in the background and you can close the terminal.</small></span>
          </label>
          {#if !autostart}<p class="hint">MacHarbor stops when you close the terminal window, and does not open OrbStack and Tailscale when you log in.</p>{/if}
        {/if}
      {:else}
        <div class="arrive" aria-hidden="true">
          <div class="water"><Waves /></div>
          <svg class="boat" width="64" height="58" viewBox="1 1 14 13">
            <path class="sail" d="M6.11 1.79L10.31 6L6.11 10.21L4.69 8.79L7.49 6L4.69 3.21Z" />
            <path class="hull" d="M2 11H14L12 13H4L2 12Z" />
          </svg>
        </div>
        <h2 tabindex="-1" bind:this={heading}>MacHarbor is ready</h2>
        <p class="sub">Open the panel at any of these addresses. Your username is <strong>{account}</strong>.</p>
        <ul class="urls">
          {#each panelURLs(info.urls, tailscale) as u (u.url)}
            <li><a href={u.url}>{u.url}</a>{#if u.note}<small>{u.note}</small>{/if}</li>
          {/each}
        </ul>
        {#if running.length}
          <p class="banner" role="status">Still installing: {names(running)}. It goes on in the background.{handOver === 'later' ? ' When it is done, MacHarbor restarts once and you log in again.' : ''}</p>
        {/if}
        {#if macPassword}
          <p class="banner" role="status">macOS still waits for your password, in a window on the Mac’s screen.{handOver === 'later' ? ' After that MacHarbor restarts once and you log in again.' : ''}</p>
        {/if}
        {#if panel === 'away'}
          <p class="banner" role="status">Tailscale access is off now, so the panel does not open from here. Use a device in your home network.</p>
        {/if}
        {#if panel === 'silent'}
          <p class="alert" role="alert">The panel does not answer at this address yet. See the messages in the terminal, or try one of the addresses above.</p>
        {/if}
      {/if}

      {#if error}<p class="alert" role="alert">{error}</p>{/if}

      {#if step !== 1}
        <div class="footer">
          {#if step > 1 && step < 5}<button class="btn" type="button" disabled={busy} onclick={() => (testing ? ((testing = false), go(4)) : go(step - 1))}>Back</button>{/if}
          {#if testing && step === 4}<button class="btn" type="button" disabled={busy} onclick={() => finish()}>Skip the test</button>{/if}
          {#if step === 5 && panel === 'away'}
            <!-- nothing to open from here -->
          {:else if step === 5}
            <button class="btn btn-primary" type="button" disabled={panel === 'waiting'} onclick={onready}>
              {#if panel === 'waiting'}<span class="spinner" aria-hidden="true"></span>Starting…{:else}Open panel{/if}
            </button>
          {:else}
            <button class="btn" class:btn-primary={step !== 2 || brew} type="submit" disabled={busy || (!account && !codeOk && step === 0 && !code.trim())}>
              {#if busy}<span class="spinner" aria-hidden="true"></span>{/if}
              {#if account && !info}Try again{:else if step === 0 && codeOk}Create account{:else if testing}Restart now{:else if step === 4 && !canTest}Finish{:else if step === 2 && !brew}Skip for now{:else}Next{/if}
            </button>
          {/if}
        </div>
      {/if}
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
  .box.wide {
    width: min(40rem, 100%);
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
    font-size: 12px;
    color: var(--text-3);
  }
  .steps li {
    flex: 1;
    display: grid;
    gap: var(--sp-2);
    align-content: start;
  }
  .steps li::before {
    content: '';
    height: 4px;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .steps li.past::before,
  .steps li.now::before {
    background: var(--accent);
  }
  .steps li.now {
    color: var(--text);
    font-weight: 600;
  }
  .arrive {
    position: relative;
    height: 80px;
    overflow: hidden;
  }
  .water {
    position: absolute;
    inset: auto 0 4px;
    opacity: 0.45;
  }
  .boat {
    position: absolute;
    bottom: 12px;
    left: 50%;
    margin-left: -32px;
    animation: sail 1.6s cubic-bezier(0.2, 0.7, 0.2, 1);
  }
  .sail {
    fill: #e57000;
  }
  .hull {
    fill: var(--text);
  }
  @keyframes sail {
    from {
      transform: translateX(-18rem);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .boat {
      animation: none;
    }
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

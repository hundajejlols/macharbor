<script>
  // The restart test: waits for the Mac and lists what came back. It works
  // without a login, because the restart ends all sessions.
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Logo from '../components/Logo.svelte';
  import Waves from '../components/Waves.svelte';
  import { api } from '../lib/api.js';
  import { notify } from '../lib/notices.svelte.js';
  import { itemStatus, phase, summary, tokenFromHash } from '../lib/restart.js';

  let { ondone } = $props();

  const token = tokenFromHash(location.hash);
  const opened = Date.now();

  let view = $state(null);
  // The browser runs on the Mac itself.
  const local = $derived(view?.local ?? ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname));
  let down = $state(false);
  let missing = $state(false);
  let waited = $state(0);
  let heading = $state(null);
  const now = $derived(phase({ view, down, missing, waited }));

  onMount(() => {
    let timer = 0;
    let gone = false;
    async function load() {
      // A request to a Mac that is off can hang for a long time.
      const stop = new AbortController();
      const limit = setTimeout(() => stop.abort(), 5000);
      try {
        const next = await api.restartTest(token, stop.signal);
        if (gone) return;
        [view, down] = [next, false];
      } catch (e) {
        if (gone) return;
        if (e.status === 404) missing = true;
        else down = true;
      } finally {
        clearTimeout(limit);
      }
      waited = (Date.now() - opened) / 1000;
      // Also after an error: the Mac restarts once the app that stopped it is closed.
      if (!missing && !view?.done) timer = setTimeout(load, view?.error ? 5000 : 1500);
    }
    load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  });

  $effect(() => {
    if (['back', 'error', 'missing'].includes(now)) heading?.focus();
  });

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      notify('Copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

<main class="wrap">
  <div class="box">
    <div class="hd">
      <Logo size={32} />
      <h1>MacHarbor</h1>
    </div>
    <div class="bd">
      {#if now === 'back'}
        <div>
          <h2 tabindex="-1" bind:this={heading}>This is what came back</h2>
          <p class="sub" role="status">{summary(view)}</p>
        </div>
        <ul>
          {#each view.items || [] as it (it.name)}
            {@const s = itemStatus(it)}
            <li class={it.state}>
              <span class="n">{it.name}{#if s.detail}<small>{s.detail}</small>{/if}</span>
              <span class="status"><Icon name={s.icon} size={14} />{s.text}</span>
            </li>
          {/each}
        </ul>
      {:else if now === 'error' || now === 'missing'}
        <h2 tabindex="-1" bind:this={heading}>The test did not run</h2>
        <p class="alert" role="alert">{now === 'error' ? view.error : 'This restart test is over or does not exist.'}</p>
      {:else}
        <div>
          <h2>Restarting the Mac</h2>
          <p class="sub">
            {local ? 'This browser closes with the Mac. MacHarbor opens this page again when it is back.' : 'Keep this page open. The Mac comes back by itself, usually in about two minutes.'}
          </p>
        </div>
        <div class="waves" role="progressbar" aria-label="Waiting for the Mac"><Waves /></div>
        <p class="sub" role="status">
          {#if now === 'going'}The Mac is shutting down.
          {:else if now === 'stuck'}The Mac has not restarted yet. An open app may be asking something on its screen.
          {:else if now === 'down'}The Mac is off or starting.
          {:else}The Mac still does not answer. Look at its screen: without automatic login, somebody has to log in there.{/if}
        </p>
        {#if view?.unlock && (now === 'down' || now === 'long')}
          <div class="note">
            <p>The disk is encrypted, so the Mac waits for you to unlock it. Do it on the Mac, or on macOS 26 from your home network when SSH is on:</p>
            <div class="cmd"><code>{view.unlock}</code><button class="btn" type="button" onclick={() => copy(view.unlock)}>Copy</button></div>
          </div>
        {/if}
      {/if}
      <div class="footer">
        <button class="btn" class:btn-primary={['back', 'error', 'missing'].includes(now)} type="button" onclick={ondone}>
          {now === 'back' ? 'Finish' : now === 'error' || now === 'missing' ? 'Open panel' : 'Stop waiting'}
        </button>
      </div>
    </div>
  </div>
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
  p {
    margin: 0;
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
  .waves {
    padding: 12px 0;
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  li {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    padding: 8px 0;
    border-bottom: 1px solid var(--box-head-border);
  }
  li:last-child {
    border: 0;
  }
  .n small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
  }
  .status {
    display: flex;
    flex: none;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-3);
  }
  .running .status,
  .worked .status {
    color: var(--success);
  }
  .failed .status {
    color: var(--danger);
  }
  .note {
    display: grid;
    gap: 8px;
    padding: 12px;
    border: 1px solid var(--warn-border);
    border-radius: var(--radius);
    background: var(--warn-soft);
  }
  .cmd {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .cmd code {
    flex: 1;
    min-width: 0;
    padding: 8px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .footer {
    display: flex;
    justify-content: flex-end;
    padding-top: var(--sp-3);
    border-top: 1px solid var(--box-head-border);
  }
</style>

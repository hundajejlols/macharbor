<script>
  // The list of programs that MacHarbor works with: in the setup and on the
  // page of this Mac.
  import { onMount } from 'svelte';
  import { api } from '../lib/api.js';
  import { notify } from '../lib/notices.svelte.js';
  import { ABOUT, action, canDownloadAll, homebrewReady, locked, progress, speed, status, summary, waiting } from '../lib/programs.js';
  import Icon from './Icon.svelte';
  import Waves from './Waves.svelte';

  // onlist: called with each answer. onfail: with an error; true when handled.
  let { onlist = () => {}, onfail = () => false } = $props();

  const EVERY_MS = 1000;
  const SAMPLES = 8;
  const ICONS = {
    homebrew: 'M7 8h9v12H7zM16 11h2.5v6H16M9 8V5h5v3',
    orbstack: 'M4 7.5 12 3l8 4.5v9L12 21l-8-4.5zM4 7.5 12 12l8-4.5M12 12v9',
    tailscale: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18',
    tart: 'M3 5h18v11H3zM9 20h6M12 16v4',
    qemu: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17zM12 10a2 2 0 1 0 0 4 2 2 0 0 0 0-4z',
  };
  const BREW_COMMAND = '/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"';
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname);
  const screen = `vnc://${location.hostname}`;

  let list = $state(null);
  let error = $state('');
  let samples = {}; // of downloads, by ID
  let rates = $state({});
  let busy = $state({}); // rows with a request, by ID
  let timer = 0;
  let gone = false;

  async function load() {
    clearTimeout(timer);
    try {
      const next = (await api.programs()).programs;
      if (gone) return;
      for (const p of next) {
        const old = samples[p.id] || [];
        const same = p.state === 'downloading' && p.unit === 'bytes' && !(old.at(-1)?.done > (p.done || 0));
        samples[p.id] = same ? [...old, { at: performance.now(), done: p.done || 0 }].slice(-SAMPLES) : [];
        rates[p.id] = speed(samples[p.id]);
      }
      list = next;
      error = '';
      onlist(next);
    } catch (e) {
      if (gone || onfail(e)) return;
      error = e.message;
    }
    clearTimeout(timer);
    timer = setTimeout(load, EVERY_MS);
  }

  onMount(() => {
    load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  });

  async function act(what, ...ids) {
    for (const id of ids) busy[id] = true;
    try {
      for (const id of ids) await (what === 'install' ? api.installProgram(id) : api.cancelProgram(id));
    } catch (e) {
      if (!onfail(e)) notify(e.message, 'error');
    }
    await load();
    // The button changes from "Download" to "Cancel": not under a double click.
    setTimeout(() => {
      for (const id of ids) busy[id] = false;
    }, 600);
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

{#if !list}
  <p class="quiet" role="status">{error || 'Looking for programs…'}</p>
{:else}
  <div class="sum">
    <span class="small" role="status">{summary(list)}</span>
    {#if canDownloadAll(list)}
      <button class="btn" type="button" onclick={() => act('install', ...waiting(list).map((p) => p.id))}>Download all</button>
    {/if}
  </div>
  {#if error}<p class="alert" role="alert">{error}</p>{/if}
  <ul>
    {#each list as p (p.id)}
      {@const about = ABOUT[p.id]}
      {@const s = status(p, list)}
      {@const a = action(p, list)}
      {@const now = progress(p, rates[p.id])}
      <li class="{p.state}" class:locked={locked(p, list)}>
        <span class="pic">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d={ICONS[p.id]} /></svg>
        </span>
        <div class="txt">
          <h3>{p.name}</h3>
          <p>{about?.what}</p>
          {#if p.state === 'missing'}<p class="small">{about?.info}</p>{/if}
          {#if s.text}
            <p class="status"><Icon name={s.icon} size={14} /><span>{s.text}</span>{#if s.detail}<span class="detail">{s.detail}</span>{/if}</p>
          {/if}
        </div>
        <div class="act">
          {#if a?.link}
            <a class="btn" href={a.link} target="_blank" rel="noreferrer">{a.label}</a>
          {:else if a}
            <button
              class="btn"
              class:btn-primary={p.id === 'homebrew' && p.state === 'missing'}
              type="button"
              disabled={a.disabled || busy[p.id]}
              aria-label="{a.label}: {p.name}"
              onclick={() => act(a.do, p.id)}>{a.label}</button
            >
          {/if}
        </div>
        {#if now}
          <div class="more">
            {#if now.percent === null}
              <div role="progressbar" aria-label={p.name}><Waves /></div>
            {:else}
              <div class="bar" role="progressbar" aria-label={p.name} aria-valuemin="0" aria-valuemax="100" aria-valuenow={now.percent}><i style:width="{now.percent}%"></i></div>
            {/if}
            {#if now.left}<div class="nums"><span>{now.left}</span><span>{now.right}</span></div>{/if}
          </div>
        {:else if p.state === 'needs'}
          <div class="more onmac">
            {#if p.need === 'password'}
              <p><strong>Type your Mac password on the Mac’s screen.</strong><br />macOS asks for it in a window there. Never type that password in a browser.</p>
            {:else if p.id === 'tailscale'}
              <p><strong>Log in to Tailscale on the Mac’s screen.</strong><br />MacHarbor opened it there. macOS also asks for permission to add a VPN. This page notices when you are done.</p>
            {:else}
              <p><strong>Finish {p.name}’s first steps on the Mac’s screen.</strong><br />MacHarbor opened it there. This page notices when you are done.</p>
            {/if}
            {#if !local}
              <details>
                <summary><Icon name="right" size={14} />My Mac has no screen</summary>
                <p>On another Mac, open Screen Sharing and connect to:</p>
                <div class="cmd"><code>{screen}</code><button class="btn" type="button" onclick={() => copy(screen)}>Copy</button></div>
                <p class="small">Screen Sharing must be on: System Settings, General, Sharing.</p>
                {#if p.id === 'homebrew'}
                  <p>Or connect with SSH and run Homebrew’s own command. It asks for the password there.</p>
                  <div class="cmd"><code>{BREW_COMMAND}</code><button class="btn" type="button" onclick={() => copy(BREW_COMMAND)}>Copy</button></div>
                {/if}
              </details>
            {/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
  {#if !homebrewReady(list) && list.some((p) => locked(p, list))}
    <p class="sr-only">The other programs can be downloaded when Homebrew is installed.</p>
  {/if}
{/if}

<style>
  .sum {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-height: 32px;
  }
  .small {
    font-size: 12px;
    color: var(--text-3);
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  li {
    display: grid;
    grid-template-columns: 32px minmax(0, 1fr) auto;
    column-gap: 12px;
    align-items: start;
    padding: 12px;
    border-bottom: 1px solid var(--box-head-border);
    transition: background-color 0.5s ease-out;
  }
  li:last-child {
    border: 0;
  }
  .pic {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    color: var(--text-2);
  }
  h3 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
  }
  .txt p {
    color: var(--text-2);
  }
  .txt .small {
    color: var(--text-3);
  }
  .txt .status {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    margin-top: 4px;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-2);
  }
  .detail {
    font-weight: 400;
    color: var(--text-3);
    overflow-wrap: anywhere;
  }
  .installed .status {
    color: var(--success);
  }
  .installed .pic {
    border-color: var(--success);
    color: var(--success);
  }
  .needs .status {
    color: var(--warn);
  }
  .failed .status {
    color: var(--danger);
  }
  .waiting .status,
  .unavailable .status,
  .locked .status {
    color: var(--text-3);
  }
  .locked {
    background: var(--surface-2);
  }
  .locked .pic,
  .locked h3,
  .locked .txt p:not(.status) {
    opacity: 0.6;
  }
  .more {
    grid-column: 2 / -1;
    display: grid;
    gap: 8px;
    min-width: 0;
    margin-top: 8px;
  }
  .bar {
    height: 8px;
    border-radius: 4px;
    background: var(--bar-track);
    overflow: hidden;
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 1s linear;
  }
  .nums {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 4px 12px;
    font-size: 12px;
    color: var(--text-2);
    font-variant-numeric: tabular-nums;
  }
  .onmac {
    padding: 12px;
    border: 1px solid var(--warn-border);
    border-radius: var(--radius);
    background: var(--warn-soft);
  }
  details {
    display: grid;
    gap: 8px;
  }
  details p {
    margin: 8px 0;
  }
  summary {
    font-size: 13px;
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
  @media (max-width: 720px) {
    li {
      grid-template-columns: 32px minmax(0, 1fr);
    }
    .act {
      grid-column: 2;
      margin-top: 8px;
    }
    .act:empty {
      display: none;
    }
  }
</style>

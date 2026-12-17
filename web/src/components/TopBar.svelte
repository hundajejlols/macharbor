<script>
  import { dismissable } from '../lib/dismiss.js';
  import { live } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link } from '../lib/router.svelte.js';
  import { api } from '../lib/api.js';
  import { badgeText, createWatcher, isInstalled, isRunning, loadStatus, panelIsStale, requestUpdate, REFRESH_MS } from '../lib/update.js';
  import UpdateDialog from './UpdateDialog.svelte';

  // treeOpen / ontoggletree drive the object drawer below 900 px.
  let { username, version = '', onlogout, treeOpen = false, ontoggletree } = $props();

  let menuOpen = $state(false);
  let menuButton = $state();

  // "New version available": read on mount and hourly; errors keep the last answer.
  let updateStatus = $state(null);
  let updateOpen = $state(false);
  let updateLate = $state(false); // the server did not come back in time
  const updateBadge = $derived(badgeText(updateStatus));

  // Follows a running update, also while the dialog is closed.
  const watcher = createWatcher({
    load: () => loadStatus(api),
    onstatus: (s) => {
      setUpdateStatus(s);
      if (updateOpen) return;
      if (s.state === 'failed') notify(`MacHarbor was not updated: ${s.error}`, 'error');
      if (isInstalled(s)) notify(`MacHarbor ${s.latest.replace(/^v/, '')} is installed. Restart MacHarbor to use it.`, 'success');
    },
    onlate: (late) => (updateLate = late),
  });

  function setUpdateStatus(s) {
    // The server was updated and this browser has signed in again in another
    // tab, so no 401 told this page that it runs the old panel.
    if (panelIsStale(version, s.current)) {
      location.reload();
      return;
    }
    updateStatus = s;
    if (isRunning(s)) watcher.start(); // also one started in another tab
  }

  $effect(() => {
    const load = () => loadStatus(api).then(setUpdateStatus).catch(() => {});
    load();
    const timer = setInterval(load, REFRESH_MS);
    return () => {
      clearInterval(timer);
      watcher.stop();
    };
  });

  async function startUpdate() {
    updateLate = false;
    setUpdateStatus(await requestUpdate(api, updateStatus.latest));
  }

  async function restartUpdate() {
    updateLate = false;
    try {
      setUpdateStatus(await api.restartUpdate());
    } catch (e) {
      // Another tab may have restarted it already: show what is true now.
      loadStatus(api).then(setUpdateStatus).catch(() => {});
      throw e;
    }
  }

  function closeMenu(e) {
    menuOpen = false;
    // Escape returns focus to the toggle; a click elsewhere keeps its target.
    if (e?.type === 'keydown') menuButton?.focus();
  }

  function onmenufocusout(e) {
    if (!e.currentTarget.contains(e.relatedTarget)) menuOpen = false;
  }
</script>

<header class="top">
  <a class="brand" href="/" use:link>
    <span class="mark" aria-hidden="true"></span>
    <span>MacHarbor</span>
    {#if version}<span class="ver" title="MacHarbor {version}">{version.replace(/^v/, '')}</span>{/if}
  </a>
  {#if updateBadge}
    <button class="update-badge" type="button" onclick={() => (updateOpen = true)}>{updateBadge}</button>
  {/if}
  {#if updateOpen && updateBadge}
    <UpdateDialog status={updateStatus} late={updateLate} onupdate={startUpdate} onrestart={restartUpdate} onclose={() => (updateOpen = false)} />
  {/if}
  {#if live.host}<span class="host" title="Host">{live.host.hostname}</span>{/if}
  {#if live.reconnecting}
    <span class="reconnect" role="status" title="Reconnecting…"><span class="spinner" aria-hidden="true"></span><span class="reconnect-text">Reconnecting…</span></span>
  {/if}

  <button
    class="btn tree-toggle"
    type="button"
    aria-expanded={treeOpen}
    aria-controls="tree"
    onclick={ontoggletree}
  >☰ Objects</button>

  <div class="sp"></div>

  <nav class="actions" aria-label="Create">
    <a class="btn btn-primary" href="/new/container" use:link>＋ Create container</a>
    <a class="btn" href="/new/machine" use:link>＋ Linux machine</a>
    <a class="btn" href="/new/compose" use:link>＋ Compose</a>
  </nav>

  <div class="menu" onfocusout={onmenufocusout}>
    <button
      class="btn"
      type="button"
      bind:this={menuButton}
      aria-expanded={menuOpen}
      aria-controls={menuOpen ? 'user-menu' : undefined}
      title="Logged-in user"
      onclick={() => (menuOpen = !menuOpen)}
    >{username} ▾</button>
    {#if menuOpen}
      <div
        class="menu-panel"
        id="user-menu"
        use:dismissable={{ onclose: closeMenu, ignore: () => [menuButton] }}
      >
        <button class="item" type="button" onclick={onlogout}>Log out</button>
      </div>
    {/if}
  </div>
</header>

<style>
  .top {
    min-height: var(--top-h);
    padding: 0.35rem var(--sp-3);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2) 14px;
    background: var(--top-bg);
    border-bottom: 1px solid var(--top-border);
  }
  .brand {
    display: inline-flex;
    align-items: center;
    gap: var(--sp-2);
    color: var(--text);
    font-weight: 700;
    font-size: 15px;
  }
  .brand:hover {
    text-decoration: none;
  }
  /* The version sits next to the name, like other server panels show it. */
  .ver {
    color: var(--text-3);
    font-weight: 400;
    font-size: 13px;
    font-variant-numeric: tabular-nums;
  }
  .update-badge {
    padding: 1px 8px;
    border: 1px solid var(--accent);
    border-radius: 999px;
    background: transparent;
    color: var(--accent);
    font-size: 12px;
    font-weight: 600;
    cursor: pointer;
  }
  .update-badge:hover {
    background: var(--accent);
    color: var(--accent-text);
  }
  .mark {
    width: 22px;
    height: 22px;
    border-radius: 5px;
    background: linear-gradient(135deg, var(--brand), var(--brand-2));
  }
  .host {
    color: var(--text-3);
    font-size: 12px;
  }
  .reconnect {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    color: var(--warn);
    font-size: 12px;
    font-weight: 600;
  }
  .sp {
    flex: 1;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--sp-2);
  }
  .tree-toggle {
    display: none;
  }
  .menu {
    position: relative;
  }
  .menu-panel {
    position: absolute;
    right: 0;
    top: calc(100% + 4px);
    z-index: 40;
    min-width: 10rem;
    padding: var(--sp-1) 0;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-lg);
  }
  .item {
    display: block;
    width: 100%;
    padding: 0.4rem var(--sp-3);
    border: 0;
    background: transparent;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .item:hover {
    background: var(--surface-hover);
  }
  @media (max-width: 900px) {
    .tree-toggle {
      display: inline-flex;
    }
  }
  @media (max-width: 640px) {
    .host {
      display: none;
    }
    /* Phones: spinner only; the text stays for screen readers. */
    .reconnect-text {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
    }
    .actions {
      order: 3;
      width: 100%;
    }
  }
</style>

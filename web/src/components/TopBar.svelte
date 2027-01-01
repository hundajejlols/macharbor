<script>
  import Icon from './Icon.svelte';
  import Logo from './Logo.svelte';
  import Menu from './Menu.svelte';
  import StoreIcon from './StoreIcon.svelte';
  import { live } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import { routeDevice } from '../lib/devices.js';
  import { link, router } from '../lib/router.svelte.js';
  import { api, events } from '../lib/api.js';
  import { badgeShort, badgeText, createWatcher, isInstalled, isRunning, loadStatus, panelIsStale, requestUpdate, REFRESH_MS } from '../lib/update.js';
  import UpdateDialog from './UpdateDialog.svelte';

  // treeOpen / ontoggletree drive the object drawer below 900 px.
  let { username, version = '', onlogout, treeOpen = false, ontoggletree } = $props();

  // Something new goes first to the device whose page is open.
  const on = $derived(routeDevice(router.route));
  const onQuery = $derived(on ? `?on=${on}` : '');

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
    // The page Settings has asked GitHub, or wants the dialog.
    const show = () => (updateOpen = true);
    events.addEventListener('update-checked', load);
    events.addEventListener('update-show', show);
    return () => {
      events.removeEventListener('update-checked', load);
      events.removeEventListener('update-show', show);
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
</script>

<header class="top">
  <button class="icon-btn tree-toggle" type="button" aria-label="Show the list of apps" aria-expanded={treeOpen} aria-controls="tree" onclick={ontoggletree}><Icon name="menu" size={20} /></button>
  <a class="brand" href="/" use:link><Logo />MacHarbor</a>
  {#if version}<span class="ver num" title="MacHarbor {version}">{version.replace(/^v/, '')}</span>{/if}
  {#if updateBadge}
    <button class="update-badge" type="button" aria-label={updateBadge} onclick={() => (updateOpen = true)}><span class="long">{updateBadge}</span><span class="short" aria-hidden="true">{badgeShort(updateStatus)}</span></button>
  {/if}
  {#if updateOpen && updateBadge}
    <UpdateDialog status={updateStatus} late={updateLate} onupdate={startUpdate} onrestart={restartUpdate} onclose={() => (updateOpen = false)} />
  {/if}
  {#if live.reconnecting}
    <span class="reconnect" role="status" title="Reconnecting…"><span class="spinner" aria-hidden="true"></span><span class="reconnect-text">Reconnecting…</span></span>
  {/if}
  <span class="sp"></span>
  <!-- One blue button per page: these have their own. -->
  <Menu class="btn new {['settings', 'library'].includes(router.route.name) ? '' : 'btn-primary'}">
    {#snippet button()}<Icon name="plus" size={14} /><span class="new-text">New</span>{/snippet}
    <a href="/new/container{onQuery}" use:link>Container</a>
    <a href="/new/compose{onQuery}" use:link>Compose project</a>
    <a href="/new/machine" use:link>Linux machine</a>
    <a href="/new/vm" use:link>Virtual machine</a>
  </Menu>
  <a class="icon-btn gear" href="/library" use:link aria-label="App library" title="App library" aria-current={router.route.name === 'library' ? 'page' : undefined}><StoreIcon /></a>
  <a class="icon-btn gear" href="/settings" use:link aria-label="Settings" title="Settings" aria-current={router.route.name === 'settings' ? 'page' : undefined}><Icon name="gear" size={20} /></a>
  <Menu class="btn who" label="Account: {username}">
    {#snippet button()}<Icon name="user" /><span class="name">{username}</span>{/snippet}
    <button type="button" onclick={onlogout}>Log out</button>
  </Menu>
</header>

<style>
  .top {
    display: flex;
    align-items: center;
    gap: 8px;
    height: var(--top-h);
    padding: 0 16px;
    background: var(--top-bg);
    border-bottom: 1px solid var(--top-border);
  }
  .gear {
    flex: none;
  }
  .gear[aria-current] {
    background: var(--selected);
    color: var(--selected-text);
  }
  .brand {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    color: var(--text);
    font-weight: 600;
    font-size: 15px;
  }
  .brand:hover {
    text-decoration: none;
  }
  .ver {
    max-width: 8rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-3);
    font-size: 12px;
  }
  .update-badge {
    min-height: 24px;
    padding: 0 8px;
    border: 1px solid var(--accent);
    border-radius: var(--radius);
    background: transparent;
    color: var(--link);
    font: inherit;
    font-size: 12px;
    font-weight: 600;
    white-space: nowrap;
    cursor: pointer;
  }
  .update-badge:hover {
    background: var(--accent);
    color: var(--accent-text);
  }
  .short {
    display: none;
  }
  .reconnect {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--warn);
    font-size: 12px;
    font-weight: 600;
  }
  .sp {
    flex: 1;
  }
  .name {
    max-width: 12rem;
    overflow: hidden;
    text-overflow: ellipsis;
    line-height: 1.4;
  }
  .tree-toggle {
    display: none;
  }
  @media (max-width: 900px) {
    .top {
      padding-right: 4px;
    }
    .tree-toggle {
      display: inline-grid;
      flex: none;
      width: 44px;
      height: 44px;
      margin-left: -12px;
    }
    .top :global(.who) {
      width: 44px;
      height: 44px;
      padding: 0;
      border-color: transparent;
    }
    .top :global(.new) {
      min-height: 40px;
    }
    .name {
      display: none;
    }
  }
  /* Phones: one row, also with the update button. */
  @media (max-width: 480px) {
    .top {
      gap: 4px;
      padding: 0 8px;
    }
    .long {
      display: none;
    }
    .short {
      display: inline;
    }
    .update-badge {
      min-height: 32px;
    }
    .ver {
      display: none; /* it is in Settings, too */
    }
    .top :global(.new) {
      width: 40px;
      padding: 0;
    }
    /* Icons only; the text stays for screen readers. */
    .new-text,
    .reconnect-text {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
    }
  }
</style>

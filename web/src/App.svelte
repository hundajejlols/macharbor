<script>
  import BackupDialog from './components/BackupDialog.svelte';
  import ConfirmDelete from './components/ConfirmDelete.svelte';
  import Notices from './components/Notices.svelte';
  import WorkloadList from './components/WorkloadList.svelte';
  import TaskBar from './components/TaskBar.svelte';
  import TopBar from './components/TopBar.svelte';
  import { deviceHref } from './lib/devices.js';
  import { dismissable } from './lib/dismiss.js';
  import { api, events } from './lib/api.js';
  import { backups, closeBackup, unwatchBackups, watchBackups } from './lib/backups.svelte.js';
  import { finishedApps } from './lib/library.js';
  import { deviceOf, live, refresh, reset, start } from './lib/live.svelte.js';
  import { notify } from './lib/notices.svelte.js';
  import { createLogout } from './lib/session.js';
  import { RESTART_PATH } from './lib/restart.js';
  import { forgetUpdate, panelIsStale, updatedTo } from './lib/update.js';
  import { tick, untrack } from 'svelte';
  import { link, navigate, router } from './lib/router.svelte.js';
  import AddDevice from './routes/AddDevice.svelte';
  import CreateCompose from './routes/CreateCompose.svelte';
  import CreateContainer from './routes/CreateContainer.svelte';
  import CreateMachine from './routes/CreateMachine.svelte';
  import CreateVM from './routes/CreateVM.svelte';
  import Detail from './routes/Detail.svelte';
  import Device from './routes/Device.svelte';
  import Library from './routes/Library.svelte';
  import Login from './routes/Login.svelte';
  import Overview from './routes/Overview.svelte';
  import Project from './routes/Project.svelte';
  import Restart from './routes/Restart.svelte';
  import Settings from './routes/Settings.svelte';
  import Setup from './routes/Setup.svelte';

  let phase = $state('loading'); // loading | setup | login | app | restart
  let username = $state('');
  let version = $state('');
  let expired = $state(false);
  let deleting = $state(null);
  let bootError = $state('');
  let treeOpen = $state(false); // list of apps, below 900 px only
  let chromeH = $state(0); // height of the sticky top bars
  let treeToggle = null;

  async function boot() {
    bootError = '';
    if (router.path === RESTART_PATH) {
      phase = 'restart'; // needs no login
      return;
    }
    try {
      const me = await api.me();
      username = me.username;
      version = me.version || '';
      forgetUpdate(); // signed in: the login screen has nothing to explain
      phase = me.setupPending ? 'setup' : 'app';
    } catch (e) {
      if (e.status === 401) phase = 'login';
      else if (e.status === 409) {
        username = ''; // no account yet
        phase = 'setup';
      } else {
        bootError = e.message;
        phase = 'loading'; // shows the error and "Try again"
      }
    }
    // A setup link opened again after the setup.
    if (phase !== 'setup' && router.path === '/setup') navigate('/', { replace: true });
  }
  boot();

  // The setup or the tab Server has asked for the restart test. Leaving it, also
  // with the back button, asks the server who is logged in now.
  $effect(() => {
    const testing = router.path === RESTART_PATH;
    untrack(() => {
      if (testing) phase = 'restart';
      else if (phase === 'restart') {
        phase = 'loading';
        boot();
      }
    });
  });

  // Live data is stopped before the server session ends, and 401s during a
  // deliberate logout are not reported as an expired session.
  const session = createLogout({ stopLive: reset, apiLogout: () => api.logout() });

  // Any 401 from the API (expired session) returns to the login screen. After
  // an update the page is loaded again, because it still runs the old panel.
  $effect(() => {
    const onUnauthorized = () => {
      if (session.isSessionExpiry(phase)) {
        if (updatedTo()) {
          location.reload();
          return;
        }
        expired = true;
        phase = 'login';
      }
    };
    events.addEventListener('unauthorized', onUnauthorized);
    return () => events.removeEventListener('unauthorized', onUnauthorized);
  });

  // Live data runs only while logged in; closed on logout/unmount.
  $effect(() => {
    if (phase !== 'app') return;
    start();
    watchBackups();
    return () => {
      reset();
      unwatchBackups();
    };
  });

  async function onlogin(name) {
    username = name;
    forgetUpdate();
    expired = false;
    const before = version;
    await boot();
    if (panelIsStale(before, version)) location.reload();
  }

  async function logout() {
    await session.logout();
    expired = false;
    deleting = null;
    phase = 'login';
    navigate('/', { replace: true });
  }

  function ondeleted(w) {
    // The next list from the server can still be seconds away.
    const d = deviceOf(w);
    const gone = new Set((w.items || [w]).map((x) => x.id));
    if (d) d.workloads = d.workloads.filter((x) => !gone.has(x.id));
    else live.workloads = live.workloads.filter((x) => !gone.has(x.id));
    notify(`Deleted ${w.name}${d ? ` on ${d.name}` : ''}`, 'success');
    if (['detail', 'project'].includes(router.route.name)) navigate(d ? deviceHref(d.id) : '/', { replace: true });
    refresh(w.device);
  }

  const titles = {
    overview: 'Overview',
    'create-container': 'New container',
    'create-compose': 'New Compose project',
    'create-machine': 'New Linux machine',
    'create-vm': 'New virtual machine',
    'add-device': 'Add device',
    device: 'Device',
    detail: 'Details',
    project: 'App',
    library: 'App library',
    settings: 'Settings',
    'not-found': 'Not found',
  };
  $effect(() => {
    document.title = phase === 'app' ? `${titles[router.route.name]} · MacHarbor` : 'MacHarbor';
  });

  // An app that was installed while the user is on another page.
  let seenTasks = [];
  $effect(() => {
    const names = finishedApps(seenTasks, live.tasks);
    seenTasks = live.tasks;
    if (untrack(() => router.route.name) !== 'library') for (const name of names) notify(`${name} is ready. Open it from the App library.`, 'success');
  });

  const ondelete = (w) => (deleting = w);

  // Navigating closes the drawer.
  $effect(() => {
    router.path;
    if (untrack(() => treeOpen)) leaveTree();
  });

  async function toggleTree(e) {
    treeToggle = e.currentTarget;
    treeOpen = !treeOpen;
    // The opened drawer takes focus (its first link).
    if (treeOpen) {
      await tick();
      document.getElementById('list-first')?.focus();
    }
  }

  // A link of the list was activated: close the drawer. Re-picking the current
  // page does not change the route, so the route effect alone would not close
  // it; focus moves to the content instead of staying in the hidden drawer.
  function onpick(e) {
    // Only client-side routed clicks (link prevents the default); a modified
    // click opening a new tab leaves the drawer as it is.
    if (treeOpen && e.defaultPrevented) leaveTree();
  }

  function leaveTree() {
    treeOpen = false;
    document.getElementById('content')?.focus({ preventScroll: true });
  }

  function closeTree(e) {
    treeOpen = false;
    if (e?.type === 'keydown') treeToggle?.focus();
  }
</script>

{#if phase === 'loading'}
  <div class="boot" role="status">
    {#if bootError}
      <p class="alert" role="alert">{bootError}</p>
      <button class="btn" type="button" onclick={boot}>Try again</button>
    {:else}
      <span class="spinner" aria-hidden="true"></span><span>Connecting to the server…</span>
    {/if}
  </div>
{:else if phase === 'setup'}
  <!-- A new component once the account exists: the password is gone from memory. -->
  {#key username}
    <Setup account={username} onready={boot} />
  {/key}
{:else if phase === 'restart'}
  <Restart ondone={() => navigate('/', { replace: true })} />
{:else if phase === 'login'}
  <Login {onlogin} {expired} />
{:else}
  <a class="skip" href="#content">Skip to content</a>
  <div class="chrome" bind:clientHeight={chromeH}>
    <TopBar {username} {version} onlogout={logout} {treeOpen} ontoggletree={toggleTree} />
  </div>
  <div class="main" style="--chrome-h:{chromeH}px">
    {#if treeOpen}<div class="tree-backdrop" aria-hidden="true"></div>{/if}
    <!-- The list of apps. Below 900 px it is a drawer. -->
    <aside
      class="tree"
      class:open={treeOpen}
      id="tree"
      aria-label="Apps"
      use:dismissable={{ onclose: (e) => treeOpen && closeTree(e), ignore: () => [treeToggle] }}
    >
      <WorkloadList {onpick} />
    </aside>
    <div id="content" tabindex="-1">
      {#key router.route.name + (router.route.params.id || '')}
        {#if router.route.name === 'overview'}
          <Overview {ondelete} />
        {:else if router.route.name === 'detail'}
          <Detail id={router.route.params.id} {ondelete} />
        {:else if router.route.name === 'project'}
          <Project name={router.route.params.id} {ondelete} />
        {:else if router.route.name === 'device'}
          <Device id={router.route.params.id} {ondelete} />
        {:else if router.route.name === 'add-device'}
          <AddDevice />
        {:else if router.route.name === 'create-container'}
          <CreateContainer />
        {:else if router.route.name === 'create-compose'}
          <CreateCompose />
        {:else if router.route.name === 'create-machine'}
          <CreateMachine />
        {:else if router.route.name === 'create-vm'}
          <CreateVM />
        {:else if router.route.name === 'library'}
          <Library id={router.route.params.id} />
        {:else if router.route.name === 'settings'}
          <Settings section={router.route.params.section} {username} {version} onrename={(name) => (username = name)} />
        {:else}
          <main class="page">
            <div class="page-hd line"><h1>Page not found</h1></div>
            <p><a href="/" use:link>Back to the overview</a></p>
          </main>
        {/if}
      {/key}
    </div>
  </div>
  <TaskBar />
  {#if deleting}
    <ConfirmDelete workload={deleting} onclose={() => (deleting = null)} {ondeleted} />
  {/if}
  {#if backups.dialog}
    <BackupDialog workload={backups.dialog} onclose={closeBackup} />
  {/if}
{/if}
<Notices />

<style>
  .boot {
    min-height: 100vh;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--sp-3);
    color: var(--text-2);
  }
  .skip {
    position: absolute;
    left: var(--sp-2);
    top: -3rem;
    z-index: 100;
    padding: var(--sp-2) var(--sp-3);
    background: var(--surface);
    border-radius: var(--radius);
  }
  .skip:focus {
    top: var(--sp-2);
  }
  #content:focus {
    outline: none;
  }
  .chrome {
    position: sticky;
    top: 0;
    z-index: 20;
  }
  .main {
    display: grid;
    grid-template-columns: var(--tree-w) minmax(0, 1fr);
    align-items: start;
    background: var(--surface);
  }
  .tree {
    position: sticky;
    top: var(--chrome-h);
    height: calc(100vh - var(--chrome-h) - var(--tasks-h, 0px));
    overflow: auto;
    background: var(--surface);
    border-right: 1px solid var(--border);
    padding: 8px 0;
  }
  .tree-backdrop {
    display: none;
  }
  @media (max-width: 900px) {
    .main {
      grid-template-columns: minmax(0, 1fr);
    }
    .tree {
      position: fixed;
      left: 0;
      top: var(--chrome-h);
      bottom: var(--tasks-h, 0px);
      z-index: 15;
      width: min(320px, 85vw);
      height: auto;
      box-shadow: var(--shadow-lg);
      transform: translateX(-100%);
      visibility: hidden;
      transition:
        transform 0.15s ease-out,
        visibility 0.15s;
    }
    .tree.open {
      transform: none;
      visibility: visible;
      transition: transform 0.15s ease-out; /* visible at once, so it can take focus */
    }
    .tree-backdrop {
      display: block;
      position: fixed;
      inset: var(--chrome-h) 0 var(--tasks-h, 0px) 0;
      z-index: 14;
      background: var(--backdrop);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .tree,
    .tree.open {
      transition: none;
    }
  }
</style>

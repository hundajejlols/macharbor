<script>
  // The app library: tiles grouped by purpose, and the page of one app, where
  // its questions, its progress and the result stay in one place.
  import { onMount, tick } from 'svelte';
  import Dialog from '../components/Dialog.svelte';
  import FieldError from '../components/FieldError.svelte';
  import Icon from '../components/Icon.svelte';
  import Waves from '../components/Waves.svelte';
  import { api } from '../lib/api.js';
  import { address, appSize, footer, formValues, notes, progress, shelves } from '../lib/library.js';
  import { projectHref } from '../lib/match.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link } from '../lib/router.svelte.js';

  let { id = '' } = $props();

  const host = location.hostname;
  let data = $state(null); // { reason, apps }
  let error = $state('');
  let query = $state('');
  let suggestion = $state(null);
  let form = $state(null); // { name, port, folder, license }
  let wrong = $state({ field: '', text: '' });
  let advanced = $state(false);
  let browsing = $state(null); // { path, parent, folders }
  let sending = $state(false);
  let asking = $state(false); // "Cancel the install?"
  let login = $state(null); // { user, password }, once the user wants to see it
  let timer = 0;
  let gone = false;

  const app = $derived(data?.apps.find((a) => a.id === id));
  const job = $derived(app?.job);
  const now = $derived(job && job.state !== 'failed' ? progress(job, app) : null);
  const groups = $derived(data ? shelves(data.apps, query) : []);
  const asksForValues = $derived(!!app && !data.reason && !job && !app.installed);

  // A password that is shown must not outlive its app.
  $effect(() => {
    if (job || !app?.installed) login = null;
  });

  async function load() {
    clearTimeout(timer);
    try {
      const next = await api.library();
      if (gone) return;
      data = next;
      error = '';
      if (asksForValues && !form) await suggest();
    } catch (e) {
      if (gone) return;
      error = e.message;
    }
    clearTimeout(timer);
    const busy = data?.apps.some((a) => a.job && a.job.state !== 'failed');
    timer = setTimeout(load, busy ? 1000 : 5000);
  }

  onMount(() => {
    load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  });

  // Free values are asked for once, when the form appears. After an error the
  // next load() asks again.
  async function suggest() {
    const s = await api.librarySuggestion(id);
    suggestion = s;
    form = { name: s.name, port: String(s.port), folder: '', license: false };
  }

  async function refuse(field, text) {
    wrong = { field, text };
    if (field === 'name' || field === 'port') advanced = true;
    await tick();
    document.getElementById(field ? `lib-${field}` : 'lib-error')?.focus();
  }

  async function send(values) {
    if (sending) return;
    sending = true;
    wrong = { field: '', text: '' };
    browsing = null;
    try {
      await api.installApp(id, values);
      form = null; // a new suggestion, should the form come back
      await load();
      await tick();
      document.getElementById('lib-panel')?.focus();
    } catch (e) {
      if (job) notify(e.message, 'error'); // "Try again" has no form
      else await refuse(e.field, e.message);
    }
    sending = false;
  }

  function install(e) {
    e.preventDefault();
    const { values, error: bad } = formValues(form);
    if (bad) refuse(bad.field, bad.text);
    else send(values);
  }

  async function changeSettings() {
    const { name, port, folder = '', license = false } = job;
    const keep = { name, port: String(port), folder, license };
    try {
      suggestion = await api.librarySuggestion(id);
      form = keep; // before the job goes: load() makes a new one when there is none
      await api.dismissApp(id);
      advanced = true;
    } catch (e) {
      notify(e.message, 'error');
    }
    await load();
  }

  async function cancel() {
    asking = false;
    try {
      await api.cancelApp(id);
    } catch (e) {
      notify(e.message, 'error');
    }
    await load();
  }

  async function browse(path) {
    try {
      browsing = await api.libraryFolders(path);
      if (wrong.field === 'folder') wrong = { field: '', text: '' };
    } catch (e) {
      refuse('folder', e.message);
    }
  }

  function choose() {
    form.folder = browsing.path;
    browsing = null;
    document.getElementById('lib-browse')?.focus();
  }

  // The password comes only when somebody asks for it.
  async function withLogin(use) {
    try {
      use(login || (await api.libraryLogin(id)));
    } catch (e) {
      notify(e.status === 404 ? 'The password is not in the settings of the app any more' : e.message, 'error');
    }
  }

  async function copy(text, what = 'Address') {
    try {
      await navigator.clipboard.writeText(text);
      notify(`${what} copied`, 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }
</script>

{#snippet icon(a, big)}
  <span class="ico" class:big><img src="/apps/{a.icon}" alt="" /></span>
{/snippet}

{#snippet addressBox(label, port)}
  <div class="address"><span>{label}</span><b class="num">{address(host, port, app.game)}</b></div>
{/snippet}

<main class="page">
  {#if id}
    <a class="back" href="/library" use:link><Icon name="back" size={14} />App library</a>
  {:else}
    <div class="page-hd">
      <h1>App library</h1>
      <input class="input search" type="search" aria-label="Search apps" placeholder="Search, for example films" bind:value={query} />
    </div>
  {/if}

  {#if error}<p class="alert" role="alert">{error}</p>{/if}
  {#if data?.reason}
    <div class="strip" role="status">
      <Icon name="alert" />
      <p><b>{data.reason}.</b> Apps run inside OrbStack. Open Programs, then come back.</p>
      <a class="btn btn-primary" href="/?tab=programs" use:link>Open Programs</a>
    </div>
  {/if}

  {#if !data}
    {#if !error}<p class="quiet" role="status">Looking at the apps…</p>{/if}
  {:else if !id}
    {#each groups as shelf (shelf.name)}
      <section class="shelf">
        <h2>{shelf.name}</h2>
        <div class="tiles">
          {#each shelf.apps as a (a.id)}
            {@const f = footer(a, !data.reason)}
            <a class="tile" href="/library/{a.id}" use:link>
              <span class="head">{@render icon(a)}<b>{a.name}</b></span>
              <span class="what">{a.what}</span>
              <span class="foot">
                <span class={f.tone}>{#if f.tone === 'ok'}<Icon name="check" size={14} />{:else if f.tone === 'bad'}<Icon name="alert" size={14} />{/if}{f.left}</span>
                <span class:go={f.right === 'Set up'}>{f.right}</span>
              </span>
            </a>
          {/each}
        </div>
      </section>
    {:else}
      <div class="empty">
        <h2>No app matches “{query}”</h2>
        <p>The library is small on purpose: each app is tested on a Mac. To run something else, use New, then Container.</p>
        <button class="btn" type="button" onclick={() => (query = '')}>Show all apps</button>
      </div>
    {/each}
  {:else if !app}
    <p>There is no such app in the library.</p>
  {:else}
    <div class="one">
      <div class="about">
        <div class="head">{@render icon(app, true)}<div><h1>{app.name}</h1><p>{app.what}</p></div></div>
        {#if !app.installed}
          <h2>After the install</h2>
          <p>{app.first}</p>
          <ol>{#each app.steps as step (step)}<li>{step}</li>{/each}</ol>
        {/if}
        {#if app.notice}<p class="hint">{app.notice}</p>{/if}
      </div>

      <section class="panel" id="lib-panel" tabindex="-1" aria-label="Install {app.name}">
        {#if job?.state === 'failed'}
          <div role="alert">
            <h3 class="bad"><Icon name="alert" />{app.name} was not installed</h3>
            <p>{job.error}</p>
          </div>
          <p class="hint">
            {job.leftover ? 'Some of what this install had made is still here. MacHarbor removes it as soon as OrbStack runs.' : 'What this install had made is removed.'} Your folders and your other apps were not touched.
          </p>
          <div class="row">
            <button class="btn btn-primary" type="button" disabled={sending || !!data.reason} onclick={() => send({ name: job.name, port: job.port, folder: job.folder || '', license: !!job.license })}>Try again</button>
            <button class="btn" type="button" onclick={changeSettings}>Change the settings</button>
          </div>
          {#if job.detail}
            <details>
              <summary><Icon name="right" size={14} />Show details</summary>
              <pre>{job.detail}</pre>
            </details>
          {/if}
        {:else if job}
          <h3>Installing {app.name}</h3>
          {#if now.percent === null}
            <div role="progressbar" aria-label="Installing {app.name}"><Waves /></div>
          {:else}
            <div class="bar" role="progressbar" aria-label="Installing {app.name}" aria-valuemin="0" aria-valuemax="100" aria-valuenow={now.percent}><i style:width="{now.percent}%"></i></div>
          {/if}
          <p class="num">{now.text}</p>
          {#if now.step >= 0}
            <ul class="parts">
              {#each [...app.parts.map((p) => `Download ${p.name}`), 'Start and check that it answers'] as part, i (part)}
                <li class:wait={i > now.step}>
                  {#if i < now.step}<span class="ok"><Icon name="check" /></span>{:else}<span class="dot" class:now={i === now.step}></span>{/if}
                  <span>{part}</span>
                </li>
              {/each}
            </ul>
            <p class="hint">You can leave this page or close the browser. The install goes on, and you find it here and in Tasks.</p>
            <div class="row"><button class="btn" type="button" onclick={() => (asking = true)}>Cancel install</button></div>
          {/if}
        {:else if app.installed}
          <h3 class={app.installed.running ? 'ok' : ''} role="status">
            {#if app.installed.running}<Icon name="check" />{app.name} is running{:else}{app.name} is installed, but stopped{/if}
          </h3>
          {#if app.installed.port}{@render addressBox(app.game ? 'Players connect to' : 'Address', app.installed.port)}{/if}
          <div class="row">
            {#if app.installed.running && app.installed.port}
              {#if !app.game}<a class="btn btn-primary" href={address(host, app.installed.port)} target="_blank" rel="noopener noreferrer">Open {app.name}<Icon name="external" size={14} /></a>{/if}
              <button class="btn" class:btn-primary={app.game} type="button" onclick={() => copy(address(host, app.installed.port, app.game))}>{app.game ? 'Copy address' : 'Copy'}</button>
            {/if}
            <a class="btn" href={projectHref(app.installed.project)} use:link>Logs and settings</a>
          </div>
          {#if app.login}
            <div class="login">
              <span>Username</span><code>admin</code><span></span>
              <button class="btn" type="button" aria-label="Copy username" onclick={() => copy('admin', 'Username')}>Copy</button>
              <span>Password</span><code>{login ? login.password : '••••••••'}</code>
              <button class="btn" type="button" aria-label="{login ? 'Hide' : 'Show'} password" onclick={() => (login ? (login = null) : withLogin((l) => (login = l)))}>{login ? 'Hide' : 'Show'}</button>
              <button class="btn" type="button" aria-label="Copy password" onclick={() => withLogin((l) => copy(l.password, 'Password'))}>Copy</button>
            </div>
            <p class="hint">MacHarbor made this password for the first login. If you change it in {app.name}, the new one is not shown here.</p>
          {/if}
          <div class="first">
            <h3>Do this first</h3>
            <p><b>{app.first}</b></p>
            <ol>{#each app.steps as step (step)}<li>{step}</li>{/each}</ol>
          </div>
        {:else if data.reason}
          <p class="note"><Icon name="alert" size={14} /><span>Install is possible when OrbStack runs.</span></p>
        {:else if form}
          <form onsubmit={install} novalidate>
            {#if app.own}
              <p class="note"><Icon name="alert" size={14} /><span>You already have {app.name}, set up by yourself{app.own.port ? `, on port ${app.own.port}` : ''}. Installing here makes a second one next to it.</span></p>
            {/if}
            {@render addressBox(app.game ? 'Players will connect to' : 'It will open at', form.port.trim() || '…')}
            {#each notes(app, suggestion, form) as text (text)}<p class="note"><Icon name="alert" size={14} /><span>{text}</span></p>{/each}

            {#if app.folder}
              <div class="field">
                <label for="lib-folder">{app.folder}</label>
                <div class="pick">
                  <input class="input" id="lib-folder" bind:value={form.folder} placeholder="No folder chosen" autocomplete="off" spellcheck="false" aria-invalid={wrong.field === 'folder'} aria-describedby="lib-folder-err lib-folder-hint" />
                  <button class="btn" type="button" id="lib-browse" aria-expanded={!!browsing} onclick={() => (browsing ? (browsing = null) : browse(form.folder.startsWith('/') ? form.folder : ''))}>Choose</button>
                </div>
                <FieldError id="lib-folder-err" text={wrong.field === 'folder' ? wrong.text : ''} />
                {#if browsing}
                  <div class="folders">
                    <div class="where">
                      <span>{browsing.path || 'This Mac'}</span>
                      {#if browsing.path}<button class="btn" type="button" onclick={choose}>Use this folder</button>{/if}
                    </div>
                    <div class="scroll">
                      {#if browsing.path}<button type="button" onclick={() => browse(browsing.parent)}><Icon name="back" size={14} />Back</button>{/if}
                      {#each browsing.folders as f (f.path)}
                        <button type="button" onclick={() => browse(f.path)}><Icon name="archive" size={14} />{f.name}</button>
                      {:else}
                        <p class="hint">No folders inside.</p>
                      {/each}
                    </div>
                  </div>
                {/if}
                <span class="hint" id="lib-folder-hint">{app.name} can read this folder. It cannot change or delete anything in it. macOS may ask on the Mac’s screen whether OrbStack may use it.</span>
              </div>
            {/if}

            {#if app.license}
              <div class="field">
                <label class="check">
                  <input type="checkbox" id="lib-license" bind:checked={form.license} onchange={() => wrong.field === 'license' && (wrong = { field: '', text: '' })} aria-invalid={wrong.field === 'license'} aria-describedby="lib-license-err" />
                  <span>I accept the <a href={app.license.url} target="_blank" rel="noopener noreferrer">{app.license.name}</a>.</span>
                </label>
                <FieldError id="lib-license-err" text={wrong.field === 'license' ? wrong.text : ''} />
              </div>
            {/if}

            <details bind:open={advanced}>
              <summary><Icon name="right" size={14} />Advanced</summary>
              <div class="adv">
                <div class="field">
                  <label for="lib-name">Name in MacHarbor</label>
                  <input class="input" id="lib-name" bind:value={form.name} autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={wrong.field === 'name'} aria-describedby="lib-name-err" />
                  <FieldError id="lib-name-err" text={wrong.field === 'name' ? wrong.text : ''} />
                </div>
                <div class="field">
                  <label for="lib-port">Port (the number at the end of the address)</label>
                  <input class="input" id="lib-port" bind:value={form.port} inputmode="numeric" autocomplete="off" aria-invalid={wrong.field === 'port'} aria-describedby="lib-port-err" />
                  <FieldError id="lib-port-err" text={wrong.field === 'port' ? wrong.text : ''} />
                </div>
              </div>
            </details>

            <p class="hint">Downloads about {appSize(app)}.{app.parts.length > 1 ? ` ${app.parts.length} parts work together. You do not set them up.` : ''} Its data stays on this Mac.</p>
            {#if wrong.text && !wrong.field}<p class="alert" id="lib-error" tabindex="-1" role="alert">{wrong.text}</p>{/if}
            <div class="row"><button class="btn btn-primary" type="submit" disabled={sending}>{sending ? 'Starting…' : `Install ${app.name}`}</button></div>
          </form>
        {:else}
          <p class="quiet" role="status">Looking for a free address…</p>
        {/if}
      </section>
    </div>
  {/if}
</main>

{#if asking && now}
  <Dialog title="Cancel the install of {app.name}?" onclose={() => (asking = false)}>
    <p>What this install made so far is removed. Your folders and other apps are not touched.</p>
    {#snippet buttons()}
      <button class="btn" type="button" onclick={() => (asking = false)}>Keep installing</button>
      <button class="btn btn-danger" type="button" onclick={cancel}>Cancel install</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .search {
    max-width: 320px;
    margin-left: auto;
  }
  .back {
    display: inline-flex;
    align-items: center;
    align-self: flex-start;
    gap: 4px;
    min-height: 32px;
    margin: 12px 0 8px;
  }
  .strip {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
    margin-bottom: 16px;
    padding: 12px;
    border: 1px solid var(--warn-border);
    border-radius: var(--radius);
    background: var(--warn-soft);
  }
  .strip p {
    flex: 1 1 240px;
  }
  .strip > :global(.icon),
  .note > :global(.icon) {
    color: var(--warn);
  }
  .shelf {
    margin-bottom: 24px;
  }
  h2,
  h3 {
    font-size: 15px;
    font-weight: 600;
  }
  .shelf h2 {
    margin-bottom: 8px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(248px, 1fr));
    gap: 12px;
  }
  .tile {
    display: grid;
    grid-template-rows: auto 1fr auto;
    gap: 8px;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    color: var(--text);
    line-height: 1.4;
  }
  .tile:hover {
    border-color: var(--text-3);
    background: var(--surface-hover);
    text-decoration: none;
  }
  .tile b {
    font-size: 15px;
    font-weight: 600;
  }
  .what {
    color: var(--text-2);
  }
  .foot {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-height: 24px;
    font-size: 12px;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .foot > span {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .ok {
    color: var(--success);
  }
  .bad {
    color: var(--danger);
  }
  .foot .ok,
  .foot .bad {
    font-weight: 600;
  }
  .foot .go {
    color: var(--link);
    font-weight: 600;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  /* The logos belong to the apps: always on white, never changed. */
  .ico {
    flex: none;
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: #fff;
  }
  .ico img {
    display: block;
    width: 24px;
    height: 24px;
    object-fit: contain;
  }
  .ico.big {
    width: 48px;
    height: 48px;
  }
  .big img {
    width: 36px;
    height: 36px;
  }
  .empty {
    display: grid;
    justify-items: start;
    gap: 8px;
    max-width: 480px;
    padding: 32px 0;
  }
  .one {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 400px;
    align-items: start;
    gap: 32px;
    max-width: 1000px;
  }
  .about,
  .panel,
  form,
  .adv,
  .first {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    align-content: start;
    gap: 12px;
  }
  .about h1 {
    font-size: 20px;
    font-weight: 600;
  }
  .panel {
    padding: 16px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
  }
  .panel:focus {
    outline: none;
  }
  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  ol {
    display: grid;
    gap: 4px;
    margin: 0;
    padding-left: 18px;
  }
  .address {
    display: grid;
    gap: 4px;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .address span {
    font-size: 12px;
    color: var(--text-3);
  }
  .address b {
    font-size: 20px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .login {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    align-items: center;
    gap: 4px 8px;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .login span {
    font-size: 12px;
    color: var(--text-3);
  }
  .login code {
    font: 13px var(--mono);
    overflow-wrap: anywhere;
  }
  .field .check {
    font-weight: 400;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .note {
    display: flex;
    gap: 8px;
    font-size: 12px;
    color: var(--text-2);
  }
  .note > :global(.icon) {
    margin-top: 2px;
  }
  .pick,
  .row {
    display: flex;
    gap: 8px;
  }
  .pick .input {
    flex: 1;
    min-width: 0;
  }
  .row {
    flex-wrap: wrap;
  }
  .folders {
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .where {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 40px;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--box-head);
    overflow-wrap: anywhere;
  }
  .where .btn {
    flex: none;
  }
  .scroll {
    max-height: 224px;
    overflow: auto;
  }
  .scroll button {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 32px;
    padding: 4px 8px;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    overflow-wrap: anywhere;
    cursor: pointer;
  }
  .scroll button:hover {
    background: var(--surface-hover);
  }
  .scroll .hint {
    padding: 8px;
  }
  summary {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    font-size: 13px;
    font-weight: 600;
    list-style: none;
    cursor: pointer;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  details[open] > summary :global(.icon) {
    transform: rotate(90deg);
  }
  .adv {
    padding: 4px 0 0 22px;
  }
  pre {
    margin: 0;
    padding: 8px;
    border-radius: var(--radius);
    background: var(--surface-2);
    font: 12px var(--mono);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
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
  .parts {
    margin: 0;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    list-style: none;
  }
  .parts li {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    padding: 4px 8px;
  }
  .parts li + li {
    border-top: 1px solid var(--border);
  }
  .wait {
    color: var(--text-3);
  }
  .dot {
    width: 8px;
    height: 8px;
    margin: 4px;
    border: 1px solid var(--border-strong);
    border-radius: 50%;
  }
  .dot.now {
    border-color: var(--accent);
    background: var(--accent);
  }
  .first {
    gap: 8px;
    padding: 12px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
  }
  @media (max-width: 1100px) {
    .one {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @media (max-width: 720px) {
    .search {
      max-width: none;
      margin: 0;
    }
    .tiles {
      grid-template-columns: minmax(0, 1fr);
    }
    .btn,
    .search,
    .pick .input,
    .adv .input,
    .scroll button,
    summary,
    .back {
      min-height: 44px;
    }
    .input {
      font-size: 16px; /* smaller makes phones zoom in */
    }
  }
</style>

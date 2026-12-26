<script>
  // Turns the Mac into a server: a step of the setup and a tab of this Mac.
  import { onMount, tick } from 'svelte';
  import { api } from '../lib/api.js';
  import { notify } from '../lib/notices.svelte.js';
  import { navigate } from '../lib/router.svelte.js';
  import { restartURL } from '../lib/restart.js';
  import { ABOUT, GROUPS, again, askable, blocked, express, expressText, hint, how, lost, moving, progress, status, steps, stillOn, summaryText, undoable, warning, wasBefore } from '../lib/server.js';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Waves from './Waves.svelte';

  // onleave: goes on to the next step; without it this is the tab in the panel.
  // onfail: with an error; true when handled.
  let { onleave = null, onfail = () => false } = $props();

  const EVERY_MS = 1000;
  const CALM_MS = 5000; // when nothing moves
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname);
  const screen = `vnc://${location.hostname}`;

  let view = $state(null); // answer of GET /api/server
  let page = $state(''); // choose | ask | summary | apply
  let answers = $state({}); // of Advanced, by ID
  let questions = $state([]); // IDs, fixed while they are asked
  let at = $state(0);
  let editing = $state(false); // one answer, back to the summary
  let busy = $state(false);
  let error = $state('');
  let heading = $state(null);
  let restarting = $state(false); // the question before the restart test
  let timer = 0;
  let gone = false;

  const item = (id) => view.items.find((it) => it.id === id);
  const all = $derived(view ? express(view) : []);
  const chosen = $derived(questions.filter((id) => answers[id]));
  const q = $derived(page === 'ask' ? item(questions[at]) : null);
  const vault = $derived(q && blocked(q, view)); // the question is about the encryption

  async function load() {
    clearTimeout(timer);
    if (document.hidden && view) {
      timer = setTimeout(load, EVERY_MS);
      return;
    }
    try {
      const next = await api.server();
      if (gone) return;
      view = next;
      if (!page) {
        page = moving(next) ? 'apply' : 'choose';
        if (onleave) show(page); // the setup moves the focus with each step
      }
      error = '';
    } catch (e) {
      if (gone || onfail(e)) return;
      error = e.message;
    }
    clearTimeout(timer);
    timer = setTimeout(load, view && !moving(view) ? CALM_MS : EVERY_MS);
  }

  onMount(() => {
    load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  });

  async function show(name) {
    page = name;
    await tick();
    heading?.focus();
  }

  async function run(ids, change = api.applyServer, stay = false) {
    busy = true;
    try {
      await change(ids);
      await load();
      if (page !== 'apply' && !stay) show('apply');
    } catch (e) {
      if (!onfail(e)) notify(e.message, 'error');
    } finally {
      busy = false;
    }
  }

  // repeat goes on with an item in its own direction.
  const repeat = (it, ids) => run(ids, it.undo ? api.undoServer : api.applyServer);

  async function restart() {
    busy = true;
    try {
      const { token } = await api.restartServer();
      navigate(restartURL(token));
    } catch (e) {
      restarting = false;
      if (!onfail(e)) notify(e.message, 'error');
    } finally {
      busy = false;
    }
  }

  async function skip(id) {
    try {
      await api.skipServer(id);
    } catch (e) {
      if (!onfail(e)) notify(e.message, 'error');
    }
    load();
  }

  function startAsking() {
    questions = askable(view).map((it) => it.id);
    answers = {};
    at = 0;
    editing = false;
    show('ask');
  }

  function answer(yes) {
    answers[questions[at]] = yes;
    if (editing || at === questions.length - 1) {
      editing = false;
      show('summary');
    } else {
      at++;
      show('ask');
    }
  }

  function back() {
    if (editing) {
      editing = false;
      show('summary');
    } else if (at) {
      at--;
      show('ask');
    } else show('choose');
  }

  function edit(id) {
    at = questions.indexOf(id);
    editing = true;
    show('ask');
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

{#snippet pic(id)}
  <span class="pic"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d={ABOUT[id].icon} /></svg></span>
{/snippet}
{#snippet command(text)}
  <div class="cmd"><code>{text}</code><button class="btn" type="button" onclick={() => copy(text)}>Copy</button></div>
{/snippet}
{#snippet noVault()}
  <p class="note">
    <strong>Disk encryption (FileVault) is on, and we keep it on.</strong> So there is no automatic login: after a restart nothing comes back until someone logs in. On macOS 26 you can
    unlock the Mac over SSH from your home network. Then everything starts by itself.
  </p>
{/snippet}

<div class="server">
  {#if !view}
    <p class="quiet" role="status">{error || 'Looking at this Mac…'}</p>
  {:else}
    {#if error}<p class="alert" role="alert">{error}</p>{/if}

    {#if page === 'choose'}
      <div>
        <h2 tabindex="-1" bind:this={heading}>Make this Mac a server</h2>
        <p class="sub">It will run all day, without a screen. Pick how to set that up.</p>
      </div>
      {#if view.macBook}
        <p class="note"><strong>This is a MacBook.</strong> Closing the lid normally puts it to sleep, so leave it open. Staying plugged in all the time also wears the battery.</p>
      {/if}
      {#if moving(view)}
        <div class="onmac" role="status">
          <p>{progress(view)}</p>
          <div class="act"><button class="btn" type="button" onclick={() => show('apply')}>Show progress</button></div>
        </div>
      {/if}
      {#if lost(view).length}
        {@const ids = lost(view).map((it) => it.id)}
        <div class="onmac" role="status">
          <p><strong>Turned off since MacHarbor set it:</strong> {ids.map((id) => ABOUT[id].name).join(', ')}. An update of macOS can do that.</p>
          <div class="act">
            <button class="btn btn-primary" type="button" disabled={busy} onclick={() => run(ids)}>Turn on again</button>
            <button class="btn" type="button" disabled={busy} onclick={() => run(ids, api.undoServer, true)}>Leave it off</button>
          </div>
        </div>
      {/if}
      <div class="modes">
        <section class="mode rec" aria-labelledby="sv-express">
          <h3 id="sv-express">Express <span class="badge">Recommended</span></h3>
          <p><strong>{all.length ? 'Does everything in the list below.' : 'Everything is already set.'}</strong></p>
          <p class="sub">{expressText(all)}</p>
          {#if all.length}
            <button class="btn btn-primary" type="button" disabled={busy} onclick={() => run(all)}>Set up everything</button>
          {:else if onleave}
            <button class="btn btn-primary" type="button" onclick={onleave}>Continue</button>
          {/if}
        </section>
        <section class="mode" aria-labelledby="sv-advanced">
          <h3 id="sv-advanced">Advanced</h3>
          <p><strong>{!askable(view).length ? 'Nothing left to ask.' : askable(view).length === 1 ? 'One question.' : `${askable(view).length} questions, one at a time.`}</strong></p>
          <p class="sub">You see what each thing does and what it costs, then say yes or no. Nothing changes before the summary.</p>
          <button class="btn" type="button" disabled={busy || !askable(view).length} onclick={startAsking}>Ask me one by one</button>
        </section>
      </div>
      <section class="what" aria-labelledby="sv-what">
        <h3 id="sv-what">What Express changes</h3>
        <div class="cols">
          {#each GROUPS as group, i (group)}
            <div class="grp">
              <h4>{group}</h4>
              <ul>
                {#each view.items.filter((it) => ABOUT[it.id].group === i) as it (it.id)}
                  {@const h = how(it, view)}
                  <li class:off={it.state === 'unavailable' || blocked(it, view)}><span>{ABOUT[it.id].name}</span><span class="how {h.tone}">{h.text}</span></li>
                {/each}
              </ul>
            </div>
          {/each}
        </div>
      </section>
      {#if view.fileVault}
        {@render noVault()}
      {/if}
      {#if warning(all)}<p class="note">{warning(all)}</p>{/if}
      {#if onleave}
        <div class="footer"><button class="btn" type="button" onclick={onleave}>{all.length ? 'Skip, keep this Mac as it is' : 'Next'}</button></div>
      {:else}
        {#if undoable(view).length}
          <section class="what" aria-labelledby="sv-undo">
            <div>
              <h3 id="sv-undo">Changed by MacHarbor</h3>
              <p class="sub">You can put each setting back to how it was before.</p>
            </div>
            <ul class="lines">
              {#each undoable(view) as it (it.id)}
                <li>
                  <span class="n">{ABOUT[it.id].name}</span>
                  <span class="how">before: {wasBefore(it)}</span>
                  <button class="btn" type="button" disabled={busy} aria-label="Undo: {ABOUT[it.id].name}" onclick={() => run([it.id], api.undoServer)}>Undo</button>
                </li>
              {/each}
            </ul>
            {#if undoable(view).length > 1}
              <div><button class="btn" type="button" disabled={busy} onclick={() => run(undoable(view).map((it) => it.id), api.undoServer)}>Undo all of them</button></div>
            {/if}
          </section>
        {/if}
        {#if view.restart}
          <section class="what" aria-labelledby="sv-test">
            <div>
              <h3 id="sv-test">Restart test</h3>
              <p class="sub">Restarts this Mac and shows what came back by itself. Good after an update of macOS.</p>
            </div>
            <div><button class="btn" type="button" disabled={busy} onclick={() => (restarting = true)}>Test a restart</button></div>
          </section>
        {/if}
      {/if}
    {:else if page === 'ask'}
      <div class="count"><span>{at + 1} of {questions.length}</span><div class="bar" aria-hidden="true"><i style:width="{((at + 1) / questions.length) * 100}%"></i></div></div>
      <div class="qhead">
        {@render pic(q.id)}
        <h2 tabindex="-1" bind:this={heading}>{vault ? 'Keep disk encryption on?' : ABOUT[q.id].ask}</h2>
      </div>
      <dl class="facts">
        {#if vault}
          <div><dt>Now</dt><dd>FileVault (disk encryption) is on. It protects your files if the Mac is stolen. Automatic login does not work with it.</dd></div>
          <div><dt>If you keep it</dt><dd>After a restart nothing comes back until someone logs in. On macOS 26 you can unlock the Mac over SSH from your home network. Then everything starts by itself.</dd></div>
          <div><dt>If you turn it off</dt><dd>The Mac logs in by itself, and whoever has it in their hands gets in.</dd></div>
        {:else}
          <div><dt>What it does</dt><dd>{ABOUT[q.id].does}</dd></div>
          <div><dt>Why</dt><dd>{ABOUT[q.id].why}</dd></div>
          <div><dt>What it costs</dt><dd>{ABOUT[q.id].cost}</dd></div>
        {/if}
      </dl>
      <p class="small">{vault ? 'MacHarbor never turns FileVault off for you.' : hint(q.id)}</p>
      <div class="answers">
        {#if vault}
          <button class="btn" type="button" aria-pressed={answers[q.id] === true} onclick={() => answer(true)}>I’ll turn FileVault off myself</button>
          <button class="btn btn-primary" type="button" aria-pressed={answers[q.id] === false} onclick={() => answer(false)}>Keep it on</button>
        {:else}
          <button class="btn" type="button" aria-pressed={answers[q.id] === false} onclick={() => answer(false)}>No, leave it</button>
          <button class="btn btn-primary" type="button" aria-pressed={answers[q.id] === true} onclick={() => answer(true)}>Yes, do it</button>
        {/if}
      </div>
      <div class="footer">
        {#if answers[q.id] !== undefined}<span class="small grow">Your answer before: {vault ? (answers[q.id] ? 'turn it off' : 'keep it on') : answers[q.id] ? 'yes' : 'no'}</span>{/if}
        <button class="btn" type="button" onclick={back}>Back</button>
      </div>
    {:else if page === 'summary'}
      {@const no = questions.filter((id) => !answers[id])}
      <div>
        <h2 tabindex="-1" bind:this={heading}>Check before we start</h2>
        <p class="sub">Nothing has been changed yet.</p>
      </div>
      {#snippet line(id)}
        <li>
          <span class="n">{ABOUT[id].name}</span>
          {#if answers[id] && !blocked(item(id), view)}{@const h = how(item(id), view)}<span class="how {h.tone}">{h.text}</span>{:else if answers[id]}<span class="how hand">you, on the Mac</span>{/if}
          <button class="linkbtn" type="button" aria-label="Change answer: {ABOUT[id].name}" onclick={() => edit(id)}>Change</button>
        </li>
      {/snippet}
      {#if chosen.length}
        <h4>Will change ({chosen.length})</h4>
        <ul class="lines">{#each chosen as id (id)}{@render line(id)}{/each}</ul>
      {/if}
      {#if no.length}
        <h4>Stays as it is ({no.length})</h4>
        <ul class="lines">{#each no as id (id)}{@render line(id)}{/each}</ul>
      {/if}
      {#if warning(chosen)}
        <p class="note">{chosen.includes('auto') && view.fileVault ? 'You chose to turn FileVault off. You do that yourself on the Mac. ' : ''}{warning(chosen)}</p>
      {/if}
      <p>{summaryText(chosen)}</p>
      <div class="footer">
        <button class="btn" type="button" onclick={() => ((at = questions.length - 1), show('ask'))}>Back</button>
        {#if chosen.length}
          <button class="btn btn-primary" type="button" disabled={busy} onclick={() => run(chosen)}>Apply {chosen.length === 1 ? '1 change' : `${chosen.length} changes`}</button>
        {:else}
          <button class="btn btn-primary" type="button" onclick={onleave || (() => show('choose'))}>{onleave ? 'Continue' : 'Done'}</button>
        {/if}
      </div>
    {:else}
      {@const passwordFailed = view.items.some((it) => it.state === 'failed' && ABOUT[it.id].way === 'password')}
      <div>
        <h2 tabindex="-1" bind:this={heading}>{view.items.some((it) => it.undo) ? 'Changing this Mac' : 'Setting up this Mac'}</h2>
        <p class="sub" role="status">{progress(view)}</p>
      </div>
      {#if view.password}
        <div class="onmac">
          <p><strong>Type your Mac password on the Mac’s screen.</strong><br />One macOS window covers all the changes that need it. Never type that password here.</p>
          <details>
            <summary><Icon name="right" size={14} />My Mac has no screen</summary>
            {#if !local}
              <p>If Screen Sharing is already on, connect from another Mac:</p>
              {@render command(screen)}
            {/if}
            <p>If SSH is already on, you can run this there instead. It asks for the password in the terminal.</p>
            {@render command(view.command)}
            <p class="small">Neither is on yet? Plug a screen and keyboard into the Mac once.</p>
          </details>
          <div><button class="btn" type="button" onclick={() => skip('password')}>Skip these for now</button></div>
        </div>
      {:else if passwordFailed}
        <div class="onmac">
          <p>You can also make these changes in a terminal on this Mac, or over SSH. It asks for the password there.</p>
          {@render command(view.command)}
        </div>
      {/if}
      <ul class="rows">
        {#each view.items as it (it.id)}
          {@const s = status(it, view)}
          <li class={it.state}>
            {@render pic(it.id)}
            <div>
              <h3>{ABOUT[it.id].name}</h3>
              <p class="status"><Icon name={s.icon} size={14} /><span>{s.text}</span>{#if s.detail}<span class="detail">{s.detail}</span>{/if}</p>
            </div>
            <div class="act">
              {#if it.state === 'failed'}
                <button class="btn" type="button" disabled={busy} aria-label="Try again: {ABOUT[it.id].name}" onclick={() => repeat(it, again(it.id, view))}>Try again</button>
              {:else if it.state === 'needs'}
                <button class="btn" type="button" disabled={busy} aria-label="Open again: {ABOUT[it.id].name}" onclick={() => repeat(it, [it.id])}>Open again</button>
                <button class="btn" type="button" aria-label="Skip for now: {ABOUT[it.id].name}" onclick={() => skip(it.id)}>Skip for now</button>
              {/if}
            </div>
            {#if it.state === 'applying'}
              <div class="more" role="progressbar" aria-label="{ABOUT[it.id].name}: applying"><Waves /></div>
            {:else if it.state === 'needs'}
              <div class="more onmac">
                <ol>
                  {#each steps(it, view) as text (text)}<li>{text}</li>{/each}
                </ol>
                <p class="small">This page notices when it is done.</p>
                {#if !local}
                  <details>
                    <summary><Icon name="right" size={14} />My Mac has no screen</summary>
                    {#if it.id === 'share'}
                      <p>Remote desktop is what you are turning on, so this one needs a screen and keyboard once. A TV with an HDMI cable works. Or skip it and do it later.</p>
                    {:else}
                      <p>If Screen Sharing is already on, connect from another Mac:</p>
                      {@render command(screen)}
                      <p>If not, plug in a screen and keyboard once, or skip this for now.</p>
                    {/if}
                  </details>
                {/if}
              </div>
            {/if}
          </li>
        {/each}
      </ul>
      <details>
        <summary><Icon name="right" size={14} />Three tips MacHarbor cannot do for you</summary>
        <ul class="tips">
          <li>Give the Mac a fixed address in your router.</li>
          <li>Use a network cable instead of Wi-Fi.</li>
          <li>A UPS (backup battery) rides out short power cuts.</li>
        </ul>
      </details>
      <div class="footer">
        {#if onleave && moving(view)}<span class="small grow">You can finish the rest later in the panel, under Server.</span>{/if}
        <button class="btn btn-primary" type="button" onclick={onleave || (() => show('choose'))}>{onleave ? 'Continue to Programs' : 'Done'}</button>
      </div>
    {/if}
  {/if}
</div>

{#if restarting}
  <Dialog title="Restart this Mac?" locked={busy} onclose={() => (restarting = false)}>
    <p>Everything that runs on this Mac stops: containers, virtual machines and open programs. It comes back in about two minutes, and you log in to the panel again. Save your work in open programs first.</p>
    {#if view.fileVault}
      <p>FileVault is on: after the restart, you must unlock the disk before anything comes back.</p>
    {:else if !stillOn(item('auto'))}
      <p>Automatic login is off: after the restart, somebody has to log in on the Mac before anything comes back.</p>
    {/if}
    {#snippet buttons()}
      <button class="btn" type="button" disabled={busy} onclick={() => (restarting = false)}>Cancel</button>
      <button class="btn btn-primary" type="button" disabled={busy} onclick={restart}>Restart now</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .server {
    display: grid;
    gap: 16px;
  }
  h2 {
    font-size: 15px;
    font-weight: 600;
  }
  h2:focus {
    outline: none;
  }
  h3,
  h4 {
    margin: 0;
    font-size: 13px;
    font-weight: 600;
  }
  p,
  ul {
    margin: 0;
  }
  .sub {
    color: var(--text-2);
    font-size: 12.5px;
  }
  .small {
    font-size: 12px;
    color: var(--text-3);
  }
  .grow {
    flex: 1;
  }
  .note,
  .onmac {
    padding: 8px 12px;
    border: 1px solid var(--warn-border);
    border-radius: var(--radius);
    background: var(--warn-soft);
  }
  .onmac {
    display: grid;
    gap: 8px;
    padding: 12px;
  }
  .modes,
  .answers {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
  }
  .answers {
    gap: 8px;
  }
  .mode {
    display: grid;
    gap: 8px;
    grid-template-rows: auto auto 1fr auto;
    padding: 16px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .mode.rec {
    border-color: var(--accent);
  }
  .mode h3 {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    font-size: 20px;
  }
  .mode .btn,
  .answers .btn {
    justify-content: center;
    width: 100%;
    min-height: 40px;
    white-space: normal;
  }
  .badge {
    padding: 0 8px;
    border-radius: 3px;
    background: var(--selected);
    color: var(--selected-text);
    font-size: 12px;
    line-height: 20px;
  }
  .what {
    display: grid;
    gap: 12px;
  }
  .what h3 {
    font-size: 15px;
  }
  .cols {
    columns: 2;
    column-gap: 32px;
  }
  .grp {
    display: grid;
    gap: 4px;
    break-inside: avoid;
    margin-bottom: 16px;
  }
  .grp ul,
  .lines,
  .rows {
    padding: 0;
    list-style: none;
  }
  .grp li,
  .lines li {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 8px;
    padding: 4px 0;
    border-bottom: 1px solid var(--box-head-border);
  }
  .grp li:last-child,
  .lines li:last-child {
    border: 0;
  }
  .grp li.off > span:first-child {
    color: var(--text-3);
    text-decoration: line-through;
  }
  .lines .n {
    flex: 1;
  }
  .how {
    flex: none;
    font-size: 12px;
    color: var(--text-3);
  }
  .how.hand {
    color: var(--warn);
    font-weight: 600;
  }
  .linkbtn {
    padding: 0;
    border: 0;
    background: none;
    color: var(--link);
    font: inherit;
    cursor: pointer;
  }
  .linkbtn:hover {
    text-decoration: underline;
  }
  .count {
    display: flex;
    align-items: center;
    gap: 12px;
    font-size: 12px;
    color: var(--text-3);
  }
  .bar {
    flex: 1;
    height: 4px;
    border-radius: 2px;
    background: var(--bar-track);
    overflow: hidden;
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 0.25s ease-out;
  }
  .qhead {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .qhead h2 {
    font-size: 20px;
  }
  .facts {
    margin: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .facts div {
    display: grid;
    grid-template-columns: 7rem minmax(0, 1fr);
    gap: 12px;
    padding: 12px;
    border-bottom: 1px solid var(--box-head-border);
  }
  .facts div:last-child {
    border: 0;
  }
  .facts dt {
    font-weight: 600;
  }
  .facts dd {
    margin: 0;
    color: var(--text-2);
  }
  .pic {
    display: grid;
    flex: none;
    place-items: center;
    width: 32px;
    height: 32px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    color: var(--text-2);
  }
  .rows {
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .rows > li {
    display: grid;
    grid-template-columns: 32px minmax(0, 1fr) auto;
    column-gap: 12px;
    align-items: start;
    padding: 12px;
    border-bottom: 1px solid var(--box-head-border);
  }
  .rows > li:last-child {
    border: 0;
  }
  .act {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .status {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    margin-top: 4px;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-3);
  }
  .detail {
    font-weight: 400;
    overflow-wrap: anywhere;
  }
  .set .status,
  .done .status,
  .undone .status,
  .done .pic,
  .set .pic {
    color: var(--success);
  }
  .done .pic,
  .set .pic {
    border-color: var(--success);
  }
  .needs .status {
    color: var(--warn);
  }
  .failed .status {
    color: var(--danger);
  }
  .more {
    grid-column: 2 / -1;
    min-width: 0;
    margin-top: 8px;
  }
  ol,
  .tips {
    display: grid;
    gap: 4px;
    margin: 0;
    padding-left: 20px;
  }
  .tips {
    margin-top: 8px;
  }
  summary {
    font-size: 13px;
  }
  details p,
  details .cmd {
    margin-top: 8px;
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
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    padding-top: 12px;
    border-top: 1px solid var(--box-head-border);
  }
  @media (max-width: 720px) {
    .modes,
    .answers {
      grid-template-columns: minmax(0, 1fr);
    }
    .answers .btn-primary {
      order: -1;
    }
    .cols {
      columns: 1;
    }
    .facts div {
      grid-template-columns: minmax(0, 1fr);
      gap: 4px;
    }
    .rows > li {
      grid-template-columns: 32px minmax(0, 1fr);
    }
    .rows .act {
      grid-column: 2;
    }
    .rows .act .btn {
      margin-top: 8px;
    }
  }
</style>

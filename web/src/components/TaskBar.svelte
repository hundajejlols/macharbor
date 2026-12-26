<script>
  // The task log at the bottom of every page: what MacHarbor did and does.
  import { MediaQuery } from 'svelte/reactivity';
  import { live } from '../lib/live.svelte.js';
  import { openAtFirst, taskDuration, taskFacts, taskStart, taskStatus, taskTitle, taskUser } from '../lib/tasks.js';
  import Icon from './Icon.svelte';

  const KEY = 'mh_tasks'; // "open" or "closed", the choice in this browser

  function stored() {
    try {
      return localStorage.getItem(KEY);
    } catch {
      return null; // storage is blocked
    }
  }

  let open = $state(openAtFirst(stored(), matchMedia('(max-width: 900px), (max-height: 600px)').matches));
  let height = $state(0);
  let shown = $state(null); // ID of the task whose details are open
  let now = $state(Date.now());

  const narrow = new MediaQuery('(max-width: 900px)'); // two columns are hidden, see the styles

  const latest = $derived(live.tasks[0]);
  const running = $derived(live.tasks.some((t) => t.state === 'running'));

  $effect(() => {
    live.tasks;
    now = Date.now();
    const timer = setInterval(() => (now = Date.now()), running ? 1000 : 60_000);
    return () => clearInterval(timer);
  });

  // The page, the list of apps and the notifications end above the bar.
  $effect(() => {
    document.documentElement.style.setProperty('--tasks-h', `${height}px`);
  });
  $effect(() => () => document.documentElement.style.removeProperty('--tasks-h'));

  function toggle() {
    open = !open;
    try {
      localStorage.setItem(KEY, open ? 'open' : 'closed');
    } catch {
      // The choice lasts until the page is loaded again.
    }
  }
</script>

{#snippet status(t)}
  {@const s = taskStatus(t)}
  <span class="st {s.tone}">
    {#if s.tone === 'running'}<span class="spinner" aria-hidden="true"></span>{:else}<i aria-hidden="true"></i>{/if}
    <span class="cut">{s.text}</span>
  </span>
{/snippet}

<section class="tasks" aria-labelledby="tasks-title" bind:offsetHeight={height}>
  <div class="hd">
    <h2 id="tasks-title">Tasks</h2>
    {#if !open && latest}
      <span class="latest"><span class="cut">{taskTitle(latest)}</span>{@render status(latest)}</span>
    {/if}
    <button class="toggle" type="button" aria-expanded={open} aria-controls="tasks-list" aria-label={open ? 'Hide tasks' : 'Show tasks'} onclick={toggle}>
      <Icon name={open ? 'down' : 'up'} size={14} />
    </button>
  </div>
  <div class="list" id="tasks-list" hidden={!open}>
    {#if live.tasks.length === 0}
      <p class="empty">Nothing yet. What you start, stop, create or back up will show here.</p>
    {:else}
      <table>
        <thead>
          <tr>
            <th class="start" scope="col">Start</th>
            <th class="dur" scope="col">Duration</th>
            <th class="user" scope="col">User</th>
            <th scope="col">Description</th>
            <th class="status" scope="col">Status</th>
          </tr>
        </thead>
        <tbody>
          {#each live.tasks as t (t.id)}
            {@const isShown = shown === t.id}
            <!-- The button in the row does the same for the keyboard. -->
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <tr class="row" class:shown={isShown} onclick={() => (shown = isShown ? null : t.id)}>
              <td class="num">{taskStart(t, now)}</td>
              <td class="dur num">{taskDuration(t, now)}</td>
              <td class="user">{taskUser(t)}</td>
              <td>
                <button class="what cut" type="button" aria-expanded={isShown}>{taskTitle(t)}</button>
              </td>
              <td>{@render status(t)}</td>
            </tr>
            {#if isShown}
              <tr class="more">
                <td colspan={narrow.current ? 3 : 5}>
                  {#if t.error}<p class="err">{t.error}</p>{/if}
                  {#each t.notes ?? [] as n, i (i)}<p>{n}</p>{/each}
                  <dl>
                    {#each taskFacts(t, now) as [k, v] (k)}<div><dt>{k}</dt><dd class="num">{v}</dd></div>{/each}
                  </dl>
                </td>
              </tr>
            {/if}
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</section>

<style>
  .tasks {
    position: sticky;
    bottom: 0;
    z-index: 16; /* above the list of apps on phones, below the top bar */
    background: var(--surface);
    border-top: 1px solid var(--border-strong);
    font-size: 12.5px;
  }
  .hd {
    position: relative;
    display: flex;
    align-items: center;
    gap: 12px;
    height: 32px;
    padding: 0 4px 0 12px;
    background: var(--box-head);
  }
  h2 {
    font-size: 12.5px;
    font-weight: 600;
  }
  .latest {
    display: flex;
    flex: 1;
    gap: 12px;
    min-width: 0;
    color: var(--text-2);
  }
  .latest > * {
    min-width: 0;
  }
  .toggle {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    margin-left: auto;
    padding: 0;
    border: 0;
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  /* The whole line opens and closes the bar. */
  .toggle::after {
    content: '';
    position: absolute;
    inset: 0;
  }
  .hd:hover .toggle {
    color: var(--text);
  }
  .toggle:focus-visible {
    outline-offset: -3px;
  }
  .list {
    height: 156px; /* the head and 5 rows */
    overflow-y: auto;
    border-top: 1px solid var(--box-head-border);
    overscroll-behavior: contain;
  }
  .list[hidden] {
    display: none;
  }
  .empty {
    padding: 12px;
    color: var(--text-3);
  }
  table {
    width: 100%;
    border-collapse: separate;
    border-spacing: 0;
    table-layout: fixed;
  }
  th {
    position: sticky;
    top: 0;
    z-index: 1;
    height: 26px;
    padding: 0 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--box-head-border);
    color: var(--text-3);
    font-size: 12px;
    font-weight: 400;
    text-align: left;
  }
  .start {
    width: 122px;
  }
  .dur {
    width: 104px;
  }
  .user {
    width: 120px;
  }
  .status {
    width: 34%;
  }
  .row {
    cursor: pointer;
  }
  .row td {
    height: 26px;
    padding: 0 12px;
    border-bottom: 1px solid var(--box-head-border);
    white-space: nowrap;
  }
  td.user {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .row:hover td {
    background: var(--surface-hover);
  }
  .row.shown td {
    border-bottom-color: transparent;
  }
  .what {
    display: block;
    width: 100%;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .shown .what {
    padding: 4px 0;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .what:focus-visible {
    outline-offset: -2px;
  }
  .cut {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .st {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .st i {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--state-stopped);
  }
  .st .spinner {
    width: 11px;
    height: 11px;
    border-width: 1.5px;
    color: var(--accent);
  }
  .ok i {
    background: var(--state-running);
  }
  .warn i {
    background: var(--state-warn);
  }
  .error {
    color: var(--danger);
  }
  .error i {
    background: var(--danger);
  }
  .muted {
    color: var(--text-3);
  }
  .more td {
    padding: 4px 12px 10px;
    border-bottom: 1px solid var(--box-head-border);
  }
  .more p {
    margin-bottom: 6px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .err {
    color: var(--danger);
  }
  dl {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 24px;
    margin: 0;
  }
  dl > div {
    display: flex;
    gap: 6px;
  }
  dt {
    color: var(--text-3);
  }
  dd {
    margin: 0;
  }
  @media (max-width: 900px) {
    .hd,
    .toggle {
      height: 40px;
    }
    .toggle {
      width: 40px;
    }
    .list {
      height: 200px;
    }
    th,
    .row td {
      padding: 0 4px 0 12px;
    }
    .row td {
      height: 34px;
    }
    .dur,
    .user {
      display: none;
    }
    .start {
      width: 100px;
    }
  }
</style>

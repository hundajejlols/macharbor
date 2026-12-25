<script>
  // The latest backups of one app, with the last daily run if it failed.
  import Icon from './Icon.svelte';
  import RestoreDialog from './RestoreDialog.svelte';
  import { appHistory, backupTarget } from '../lib/backups.js';
  import { backups, openBackup } from '../lib/backups.svelte.js';
  import { formatBytes } from '../lib/format.js';
  import { link } from '../lib/router.svelte.js';

  let { app } = $props();
  const SHOWN = 5;

  let restoring = $state(null);
  const list = $derived(backups.list);
  const all = $derived(appHistory(list, backupTarget(app.items[0])));
  const running = $derived(list?.job?.state === 'running');
  const thisYear = new Date().getFullYear();
  const date = (s) => {
    const d = new Date(s);
    return d.toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', year: d.getFullYear() === thisYear ? undefined : 'numeric' });
  };
</script>

<section class="sec">
  <div class="sec-hd">
    <h2>Backups</h2>
    <button class="btn" type="button" onclick={() => openBackup(app.items[0])}><Icon name="archive" size={14} />Back up now</button>
  </div>
  {#if !list}
    <p class="quiet" role="status">{backups.error || 'Loading…'}</p>
  {:else if !list.available && !all.length}
    <p class="quiet">The backups are shown when the backup folder is available.</p>
  {:else if !all.length}
    <p class="quiet">No backups yet.</p>
  {:else}
    <ul>
      {#each all.slice(0, SHOWN) as e (e.backup?.id ?? e.label)}
        <li>
          <time class="num" datetime={e.when}>{date(e.when)}</time>
          {#if e.backup}
            <span class="num">{formatBytes(e.backup.bytes)}</span>
            <button class="lnk" type="button" aria-label="Restore the backup from {date(e.when)}" disabled={running} onclick={() => (restoring = e.backup)}>Restore</button>
          {:else}
            <span class="tag">{e.label}</span><span class="why">{e.error}</span>
          {/if}
        </li>
      {/each}
    </ul>
    {#if all.length > SHOWN}<p class="more"><a href="/?tab=backups" use:link>All backups</a></p>{/if}
  {/if}
</section>

{#if restoring}
  <RestoreDialog backup={restoring} onclose={() => (restoring = null)} />
{/if}

<style>
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 16px;
    padding: 8px 0;
    border-bottom: 1px solid var(--box-head-border);
  }
  time {
    min-width: 128px;
    color: var(--text-2);
  }
  .why {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .lnk {
    min-height: 24px;
    padding: 0;
    border: 0;
    background: none;
    color: var(--link);
    font: inherit;
    cursor: pointer;
  }
  .lnk:hover:not(:disabled) {
    text-decoration: underline;
  }
  .lnk:disabled {
    color: var(--text-3);
    cursor: not-allowed;
  }
  .more {
    margin-top: 8px;
  }
  @media (max-width: 720px) {
    .lnk {
      min-height: 44px;
      padding: 0 12px;
      margin: -8px -12px;
    }
  }
</style>

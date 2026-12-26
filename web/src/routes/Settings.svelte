<script>
  // The choices about MacHarbor itself. The address names the section; on a
  // phone /settings is the list of sections.
  import Access from '../components/settings/Access.svelte';
  import About from '../components/settings/About.svelte';
  import Account from '../components/settings/Account.svelte';
  import Consoles from '../components/settings/Consoles.svelte';
  import General from '../components/settings/General.svelte';
  import Remove from '../components/settings/Remove.svelte';
  import Updates from '../components/settings/Updates.svelte';
  import Icon from '../components/Icon.svelte';
  import { link } from '../lib/router.svelte.js';
  import { SECTIONS, sectionOf } from '../lib/settings.js';
  import { createSettings } from '../lib/settings.svelte.js';

  let { section = '', username, version, onrename } = $props();

  const s = createSettings();
  s.load();
  const now = $derived(sectionOf(section));

  // "Saved" belongs to the section that is left.
  $effect(() => {
    section;
    s.mark('');
  });
</script>

<main class="page">
  <div class="page-hd line"><h1>Settings</h1></div>
  <div class="cols" class:open={section}>
    <nav aria-label="Sections of the settings">
      {#each SECTIONS as x (x.id)}
        <a href="/settings/{x.id}" use:link aria-current={x === now ? 'page' : undefined}><span>{x.name}<small>{x.about}</small></span><Icon name="right" /></a>
      {/each}
    </nav>
    <div class="detail">
      <a class="back" href="/settings" use:link><Icon name="back" />All settings</a>
      {#if !now}
        <p>There is no such section. <a href="/settings" use:link>All settings</a></p>
      {:else if !s.view}
        {#if s.failed}
          <p class="alert" role="alert">{s.failed}</p>
          <p class="again"><button class="btn" type="button" onclick={s.load}>Try again</button></p>
        {:else}
          <p class="note" role="status">Loading…</p>
        {/if}
      {:else}
        {#key now.id}
          {#if now.id === 'general'}<General {s} />
          {:else if now.id === 'account'}<Account {s} {username} {onrename} />
          {:else if now.id === 'consoles'}<Consoles {s} />
          {:else if now.id === 'access'}<Access {s} />
          {:else if now.id === 'updates'}<Updates {s} {version} />
          {:else if now.id === 'about'}<About {s} {version} />
          {:else}<Remove {s} />{/if}
        {/key}
        {#if now.id === 'general'}
          <p class="note">
            Switches and lists save at once. Where a Save button appears, nothing changes until you press it.<br />
            Set up in their own place: <a href="/?tab=backups" use:link>Backups</a> (folder, time, how many to keep), <a href="/?tab=server" use:link>Server</a> (sleep, restarts, remote access) and
            <a href="/?tab=programs" use:link>Programs</a>.
          </p>
        {/if}
      {/if}
    </div>
  </div>
</main>

<style>
  .cols {
    display: grid;
    grid-template-columns: 176px minmax(0, 680px);
    gap: 32px;
  }
  nav {
    position: sticky;
    top: calc(var(--chrome-h, 0px) + 16px);
    display: grid;
    align-content: start;
    gap: 4px;
  }
  nav a {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: 32px;
    padding: 0 8px;
    border-radius: var(--radius);
    color: var(--text);
  }
  nav a:hover {
    background: var(--surface-2);
    text-decoration: none;
  }
  nav a[aria-current] {
    background: var(--selected);
    color: var(--selected-text);
    font-weight: 600;
  }
  small,
  nav a > :global(.icon),
  .back {
    display: none;
  }
  .note {
    padding-top: 12px;
    color: var(--text-3);
    font-size: 12px;
  }
  .again {
    margin-top: 12px;
  }
  /* Shared by the sections */
  .detail :global(.group + .group) {
    margin-top: 24px;
  }
  .detail :global(.group > h2) {
    padding-bottom: 8px;
    border-bottom: 1px solid var(--border);
    font-size: 15px;
    font-weight: 600;
  }
  .detail :global(select.input) {
    width: auto;
  }
  .detail :global(.savebar) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  @media (max-width: 720px) {
    .cols {
      display: block;
    }
    .cols:not(.open) .detail,
    .cols.open nav {
      display: none;
    }
    nav {
      position: static;
      gap: 0;
      margin-top: -16px;
    }
    nav a,
    nav a[aria-current] {
      min-height: 56px;
      padding: 8px 0;
      border-bottom: 1px solid var(--box-head-border);
      border-radius: 0;
      background: none;
      color: var(--text);
      font-size: 15px;
      font-weight: 400;
    }
    small {
      display: block;
      margin-top: 4px;
      color: var(--text-3);
      font-size: 12px;
    }
    nav a > :global(.icon) {
      display: block;
      color: var(--text-3);
    }
    .back {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      min-height: 44px;
      margin-top: -12px;
    }
    .detail :global(.btn),
    .detail :global(.input) {
      min-height: 44px;
    }
    .detail :global(.input) {
      font-size: 16px; /* smaller makes iOS zoom in */
    }
  }
</style>

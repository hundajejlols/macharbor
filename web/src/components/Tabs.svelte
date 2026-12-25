<script>
  // The views of a page as links, so that a reload keeps the open one.
  import { link } from '../lib/router.svelte.js';

  // tabs: [{ value, label, tag }]; the first one has the plain address.
  let { tabs, current, path } = $props();
</script>

<nav class="tabs" aria-label="Views">
  {#each tabs as t, i (t.value)}
    <a href={i === 0 ? path : `${path}?tab=${t.value}`} use:link aria-current={t.value === current ? 'page' : undefined}
      >{t.label}{#if t.tag}<span class="tag">{t.tag}</span>{/if}</a
    >
  {/each}
</nav>

<style>
  .tabs {
    display: flex;
    gap: 24px;
    margin: 0 calc(-1 * var(--pg-x)) 16px;
    padding: 0 var(--pg-x);
    border-bottom: 1px solid var(--border);
  }
  a {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 40px;
    color: var(--text-2);
    border-bottom: 2px solid transparent;
  }
  a:hover {
    color: var(--text);
    text-decoration: none;
  }
  a[aria-current] {
    color: var(--selected-text);
    border-color: var(--accent);
    font-weight: 600;
  }
  @media (max-width: 720px) {
    a {
      min-height: 44px;
    }
  }
</style>

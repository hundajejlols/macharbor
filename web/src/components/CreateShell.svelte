<script>
  import Icon from './Icon.svelte';
  import { link } from '../lib/router.svelte.js';

  // tabs: show the image/compose switch for container creation.
  let { title, current = '', tabs = false, children } = $props();
</script>

<main class="create">
  <div class="create-hd">
    <a class="back" href="/" use:link><Icon name="back" size={14} />Node</a>
    <h1>{title}</h1>
  </div>
  <div class="pane">
    {#if tabs}
      <nav class="tabs" aria-label="Creation method">
        <a href="/new/container" use:link aria-current={current === 'container' ? 'page' : undefined}><Icon name="box" size={14} />From an image</a>
        <a href="/new/compose" use:link aria-current={current === 'compose' ? 'page' : undefined}><Icon name="layers" size={14} />From a Compose file</a>
      </nav>
    {/if}
    {@render children()}
  </div>
</main>

<style>
  .create {
    min-height: calc(100vh - var(--chrome-h, 0px));
  }
  /* Page header, as on the node and object pages */
  .create-hd {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2) var(--sp-3);
    min-width: 0;
    padding: 8px 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    font-size: 12.5px;
    color: var(--text-2);
  }
  h1 {
    font-size: 15px;
    font-weight: 600;
    min-width: 0;
  }
  .pane {
    display: grid;
    gap: 12px;
    max-width: 48rem;
    padding: 12px;
  }
  /* Tab strip in the classic look: selected tab like the selected tree row */
  .tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 2px;
    border-bottom: 1px solid var(--border);
  }
  .tabs a {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    margin-bottom: -1px;
    padding: 6px 12px;
    border: 1px solid transparent;
    border-radius: var(--radius) var(--radius) 0 0;
    color: var(--text-2);
    font-size: 12.5px;
    font-weight: 550;
  }
  .tabs a:hover {
    text-decoration: none;
    color: var(--text);
    background: var(--surface-hover);
  }
  .tabs a[aria-current='page'] {
    background: var(--selected);
    border-color: var(--border);
    border-bottom-color: var(--selected);
    color: var(--selected-text);
    font-weight: 600;
  }
  @media (max-width: 640px) {
    .pane {
      padding: var(--sp-2);
      gap: var(--sp-2);
    }
  }
</style>

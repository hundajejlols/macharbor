<script>
  // A classic-look box: grey header with a title, optional muted meta text
  // and optional extras on the right (aside), then the body.
  // flush: no body padding (tables); wide: spans the whole box grid.
  let { title, meta = '', aside, children, wide = false, flush = false } = $props();
</script>

<section class="box" class:wide>
  <header class="hd">
    <h2>{title}{#if meta}<small>{meta}</small>{/if}</h2>
    {#if aside}<div class="aside">{@render aside()}</div>{/if}
  </header>
  <div class="bd" class:flush>{@render children?.()}</div>
</section>

<style>
  .box {
    min-width: 0;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .wide {
    grid-column: 1 / -1;
  }
  .hd {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--sp-1) var(--sp-3);
    min-height: 2.15rem;
    padding: 0.3rem 10px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  h2 {
    font-size: 12.5px;
    font-weight: 600;
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 var(--sp-2);
  }
  small {
    font-size: 12px;
    font-weight: 400;
    color: var(--text-3);
  }
  .aside {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2);
  }
  .bd {
    padding: 10px;
  }
  .bd.flush {
    padding: 0;
  }
</style>

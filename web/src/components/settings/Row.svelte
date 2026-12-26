<script>
  // One setting: its name, a sentence, the control, and below it what needs the
  // whole width. id connects it to "Saved" and to the error of the settings s.
  import Icon from '../Icon.svelte';

  let { s, id, title, text = '', control = null, children = null } = $props();
</script>

<div class="row">
  <div class="what">
    <h3>{title}</h3>
    {#if text}<p>{text}</p>{/if}
  </div>
  <div class="ctl">
    {#if s.saved === id}<span class="ok" role="status"><Icon name="check" size={14} />Saved</span>{/if}
    {@render control?.()}
  </div>
  {#if children || s.error.key === id}
    <div class="wide">
      {#if s.error.key === id}<p class="err" role="alert"><Icon name="alert" size={14} /><span>{s.error.text}</span></p>{/if}
      {@render children?.()}
    </div>
  {/if}
</div>

<style>
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 8px 16px;
    align-items: center;
    padding: 12px 0;
    border-bottom: 1px solid var(--box-head-border);
  }
  h3 {
    font-size: 13px;
    font-weight: 600;
  }
  .what p {
    max-width: 56ch;
    margin-top: 4px;
    color: var(--text-3);
    font-size: 12px;
  }
  .ctl {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
  }
  .wide {
    display: grid;
    grid-column: 1 / -1;
    justify-items: start;
    gap: 12px;
  }
  .ok {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--success);
    font-size: 12px;
    font-weight: 600;
  }
  .err {
    display: flex;
    gap: 8px;
    color: var(--danger);
    font-size: 12px;
    font-weight: 600;
  }
  @media (max-width: 720px) {
    .row {
      grid-template-columns: minmax(0, 1fr);
    }
    .ctl {
      justify-content: flex-start;
    }
    .ctl:empty {
      display: none;
    }
  }
</style>

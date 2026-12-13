<script>
  // Editable list of rows with one or two text columns (ports, volumes, env).
  import Icon from './Icon.svelte';

  let { rows = $bindable(), legend, hint = '', columns, addLabel, disabled = false } = $props();
  let uid = $props.id();

  function add() {
    rows.push(Object.fromEntries(columns.map((c) => [c.key, ''])));
  }
  function remove(i) {
    rows.splice(i, 1);
  }
</script>

<fieldset class="rows" {disabled}>
  <legend class="label">{legend}</legend>
  {#if hint}<p class="hint">{hint}</p>{/if}
  {#each rows as row, i (row)}
    <div class="row" style="--cols:{columns.length}">
      {#each columns as c (c.key)}
        <label class="sr-only" for="{uid}-{i}-{c.key}">{c.label} {i + 1}</label>
        <input id="{uid}-{i}-{c.key}" class="input mono" bind:value={row[c.key]} placeholder={c.placeholder} autocomplete="off" autocapitalize="off" spellcheck="false" />
      {/each}
      <button class="icon-btn danger" type="button" aria-label="Delete row {i + 1}: {legend}" onclick={() => remove(i)}><Icon name="close" size={14} /></button>
    </div>
  {/each}
  <div><button class="btn btn-ghost add" type="button" onclick={add}><Icon name="plus" size={14} />{addLabel}</button></div>
</fieldset>

<style>
  .rows {
    display: grid;
    gap: var(--sp-2);
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  legend {
    padding: 0;
    margin-bottom: 0.35rem;
  }
  .row {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr)) auto;
    gap: var(--sp-2);
    align-items: center;
  }
  .add {
    padding-left: 0.4rem;
    color: var(--link);
  }
</style>

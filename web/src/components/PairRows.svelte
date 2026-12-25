<script>
  // A list of rows with two fields each: ports, folders, variables.
  // Field ids are <prefix>-<row>-<key>; errors maps "<name>-<row>-<key>" to a
  // message, see checkContainer.
  import { tick } from 'svelte';
  import FieldError from './FieldError.svelte';
  import Icon from './Icon.svelte';

  let { rows = $bindable(), name, legend, hint = '', columns, addLabel, errors = {}, disabled = false } = $props();
  let add = $state();
  const id = (i, key) => `${name}-${i}-${key}`;

  async function append() {
    rows.push(Object.fromEntries(columns.map((c) => [c.key, ''])));
    await tick();
    document.getElementById(id(rows.length - 1, columns[0].key))?.focus();
  }

  function remove(i) {
    rows.splice(i, 1);
    add.focus();
  }
</script>

<fieldset {disabled}>
  <legend class="label">{legend}</legend>
  {#if hint}<p class="hint" id="{name}-hint">{hint}</p>{/if}
  {#each rows as row, i (row)}
    <div class="pair">
      {#each columns as c, n (c.key)}
        {@const err = errors[id(i, c.key)]}
        <div class="f">
          <label class:sr-only={i > 0} for={id(i, c.key)}>{c.label}{#if i > 0}{' '}{i + 1}{/if}</label>
          <input
            id={id(i, c.key)}
            class="input {c.mono ? 'mono' : 'num'}"
            bind:value={row[c.key]}
            placeholder={i === 0 ? c.placeholder : undefined}
            inputmode={c.inputmode}
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            aria-invalid={err ? 'true' : undefined}
            aria-describedby={err ? `${id(i, c.key)}-e` : hint && n === 0 ? `${name}-hint` : undefined}
          />
        </div>
      {/each}
      <button class="icon-btn" type="button" title="Remove" aria-label="Remove row {i + 1}: {legend}" onclick={() => remove(i)}><Icon name="close" size={14} /></button>
      {#each columns as c (c.key)}
        {#if errors[id(i, c.key)]}<div class="e"><FieldError id="{id(i, c.key)}-e" text={errors[id(i, c.key)]} /></div>{/if}
      {/each}
    </div>
  {/each}
  <button class="btn btn-ghost add" type="button" bind:this={add} onclick={append}><Icon name="plus" size={14} />{addLabel}</button>
</fieldset>

<style>
  fieldset {
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }
  legend {
    margin-bottom: 4px;
    padding: 0;
  }
  .hint {
    margin-bottom: 4px;
  }
  .pair {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
    gap: 4px 8px;
    align-items: end;
    margin-bottom: 8px;
  }
  .f {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  label {
    color: var(--text-3);
    font-size: 12px;
    font-weight: 400;
  }
  .e {
    grid-column: 1 / -1;
  }
  .add {
    padding: 0 8px 0 0;
    color: var(--link);
  }
</style>

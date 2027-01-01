<script>
  // Where something new goes: the Mac ('') or a device. Nothing to choose while
  // there is only the Mac.
  import { deviceTag } from '../lib/devices.js';
  import { formatBytes } from '../lib/format.js';
  import { live, macName } from '../lib/live.svelte.js';

  // wanted: the device of the page before this one. It is taken as soon as it is
  // known to answer, unless the user has chosen.
  let { value = $bindable(''), wanted = '', disabled = false } = $props();
  let chosen = false;

  const facts = (h) => (h ? `${formatBytes(h.memTotal)} memory, ${formatBytes(h.diskTotal - h.diskUsed)} free on disk` : '');
  const places = $derived([
    { id: '', name: macName(), about: facts(live.host), no: false },
    ...live.devices.map((d) => {
      const why = d.link === 'connecting' ? 'Connecting…' : deviceTag(d);
      return { id: d.id, name: d.name, about: why || facts(d.host), no: !!why };
    }),
  ]);

  $effect(() => {
    if (chosen || disabled || !wanted) return;
    if (places.some((p) => p.id === wanted && !p.no)) {
      chosen = true;
      value = wanted;
    }
  });
</script>

{#if live.devices.length}
  <fieldset {disabled}>
    <legend>Device</legend>
    {#each places as p (p.id)}
      <label class:no={p.no} class:on={value === p.id}>
        <input type="radio" name="device" value={p.id} bind:group={value} onchange={() => (chosen = true)} disabled={p.no} />
        <span><b>{p.name}</b><small>{p.about}</small></span>
      </label>
    {/each}
  </fieldset>
{/if}

<style>
  fieldset {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }
  legend {
    margin-bottom: 4px;
    padding: 0;
    font-size: 12.5px;
    font-weight: 600;
  }
  label {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    min-width: 240px;
    max-width: 100%;
    min-height: 44px;
    padding: 8px 12px;
    border: 1px solid var(--input-border);
    border-radius: var(--radius);
    cursor: pointer;
  }
  input {
    width: 16px;
    height: 16px;
    margin: 1px 0 0;
    accent-color: var(--accent);
  }
  span {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  b {
    display: block;
    font-weight: 600;
  }
  small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
  }
  .on {
    border-color: var(--accent);
    background: var(--selected);
  }
  .on small {
    color: var(--selected-text);
  }
  .no {
    border-style: dashed;
    border-color: var(--border-strong);
    cursor: default;
  }
  .no b {
    color: var(--text-3);
  }
  @media (max-width: 720px) {
    label {
      width: 100%;
    }
  }
</style>

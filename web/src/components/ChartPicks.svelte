<script>
  // The period and the kind of values of the charts below it.
  import { KINDS, RANGES } from '../lib/chart.js';

  let { range = $bindable('hour'), kind = $bindable('avg'), values = true } = $props();
</script>

<select class="input pick" aria-label="Time range of the charts" bind:value={range}>
  {#each RANGES as r (r.value)}<option value={r.value}>{r.label}</option>{/each}
</select>
{#if values}<select class="input pick" aria-label="Values in the charts" bind:value={kind}>
  {#each KINDS as k (k.value)}<option value={k.value}>{k.label}</option>{/each}
</select>{/if}

<style>
  select.pick {
    width: auto;
    padding: 0 4px;
    font-size: 13px;
  }
</style>

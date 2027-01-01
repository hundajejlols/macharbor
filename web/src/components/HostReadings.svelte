<script>
  // The live readings of the Mac or of a device.
  import { formatBytes, formatPercent, formatRate, percentOf } from '../lib/format.js';
  import { barPercent } from '../lib/overview.js';

  // off: the device does not answer, so nothing is known.
  let { host: h, off = false } = $props();
  const readings = $derived(
    h && [
      { name: 'CPU', percent: h.cpuPercent, rest: '' },
      { name: 'Memory', percent: percentOf(h.memUsed, h.memTotal), rest: `of ${formatBytes(h.memTotal)}` },
      { name: 'Disk', percent: percentOf(h.diskUsed, h.diskTotal), rest: `of ${formatBytes(h.diskTotal)}` },
    ],
  );
</script>

{#if off}
  <dl class="mac off">
    {#each ['CPU', 'Memory', 'Disk', 'Network'] as name (name)}
      <div>
        <dt>{name}</dt>
        <dd><b aria-hidden="true">–</b><span class="sr-only">not known</span></dd>
      </div>
    {/each}
  </dl>
{:else if readings}
  <dl class="mac">
    {#each readings as r (r.name)}
      <div>
        <dt>{r.name}</dt>
        <dd class="num">
          <b>{formatPercent(r.percent)}</b> {r.rest}
          <span class="bar" class:hot={r.percent >= 90} aria-hidden="true"><i style:width="{barPercent(r.percent)}%"></i></span>
        </dd>
      </div>
    {/each}
    <div>
      <dt>Network</dt>
      <dd class="num"><b>{formatRate(h.netRxBps)}</b> in, {formatRate(h.netTxBps)} out</dd>
    </div>
  </dl>
{:else}
  <p class="quiet mac" role="status">Loading…</p>
{/if}

<style>
  .mac {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 24px;
    margin: 0 0 24px;
  }
  .mac dt {
    color: var(--text-3);
    font-size: 12px;
  }
  .mac dd {
    margin: 0;
    color: var(--text-2);
  }
  .mac b {
    color: var(--text);
    font-size: 15px;
    font-weight: 600;
  }
  .bar {
    display: block;
    height: 4px;
    margin-top: 8px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--bar-track);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .bar.hot i {
    background: var(--state-warn);
  }
  .off b {
    color: var(--text-3);
  }
  @media (max-width: 720px) {
    .mac {
      grid-template-columns: 1fr 1fr;
      gap: 16px;
    }
  }
</style>

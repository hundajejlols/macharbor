<script>
  // Facts about an app that are rarely needed, closed at first.
  import Icon from './Icon.svelte';
  import { parsePorts } from '../lib/format.js';

  let { app, details } = $props();
  const KIND = { compose: 'Compose project', container: 'Docker container', machine: 'Linux machine' };
  const uniq = (list) => [...new Set(list.filter(Boolean))];
  const many = $derived(app.items.length > 1);
  const rows = $derived(
    [
      ['Type', [KIND[app.kind] || app.kind]],
      [app.items.some((w) => w.vmid) && (many ? 'Numbers' : 'Number'), uniq(app.items.map((w) => w.vmid))],
      [many ? 'Images' : 'Image', uniq(app.items.map((w) => w.image)), true],
      ['Ports', uniq(app.items.flatMap((w) => parsePorts(w.ports).map((p) => p.label)))],
      [app.kind !== 'machine' && (many ? 'Container IDs' : 'Container ID'), app.items.map((w) => (many ? `${w.name}: ` : '') + w.id.split('/').pop().slice(0, 12)), true],
      ['Folders on this Mac', details?.folders ?? [], true],
      ['Created', details?.created ? [new Date(details.created).toLocaleDateString('en-GB', { dateStyle: 'long' })] : []],
    ].filter(([name, values]) => name && values.length),
  );
</script>

<section class="sec">
  <details>
    <summary><Icon name="right" size={14} />Technical details</summary>
    <dl>
      {#each rows as [name, values, mono] (name)}
        <dt>{name}</dt>
        <dd class:mono>{#each values as v (v)}<div>{v}</div>{/each}</dd>
      {/each}
    </dl>
  </details>
</section>

<style>
  dl {
    display: grid;
    grid-template-columns: 152px minmax(0, 1fr);
    gap: 8px 16px;
    margin: 8px 0 0;
  }
  dt {
    color: var(--text-3);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  dd div + div {
    margin-top: 4px;
  }
  @media (max-width: 720px) {
    dl {
      grid-template-columns: 120px minmax(0, 1fr);
    }
  }
</style>

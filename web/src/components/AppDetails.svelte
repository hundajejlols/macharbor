<script>
  // Facts about an app. For virtual machines, renders the Variant B
  // "Virtual machine" card-table and/or collapsible "Technical details".
  import Icon from './Icon.svelte';
  import { parsePorts } from '../lib/format.js';
  import { deviceOf } from '../lib/live.svelte.js';
  import { engineName } from '../lib/overview.js';
  import { vmOSLabel } from '../lib/vms.js';

  let { app, details, part = 'all' } = $props();
  const KIND = { compose: 'Compose project', container: 'Docker container', machine: 'Linux machine', vm: 'Virtual machine' };
  const uniq = (list) => [...new Set(list.filter(Boolean))];
  const many = $derived(app.items.length > 1);
  const vm = $derived(app.kind === 'vm' ? app.items[0] : null);

  function formatDate(v) {
    return v ? new Date(v).toLocaleDateString('en-GB', { dateStyle: 'long' }) : '';
  }

  function formatNetwork(net, iface) {
    if (!net) return '';
    if (net === 'bridged') return iface ? `Bridged (${iface})` : 'Bridged';
    if (net === 'nat') return 'NAT';
    return net;
  }

  const vmCardRows = $derived.by(() => {
    if (!vm) return [];
    const cpu = vm.cpu ?? details?.cpu;
    const memMB = vm.memoryMB ?? details?.memoryMB;
    const diskGB = vm.diskGB ?? details?.diskGB;
    const net = formatNetwork(vm.network ?? details?.network, vm.bridgeIf ?? details?.bridgeIf);
    return [
      ['System', vmOSLabel(vm.os)],
      ['Engine', vm.engine ? engineName(vm.engine) : ''],
      ['vCPU', cpu > 0 ? String(cpu) : ''],
      ['Memory', memMB > 0 ? `${Math.round(memMB / 1024)} GB` : ''],
      ['Disk', diskGB > 0 ? `${diskGB} GB` : ''],
      ['Network', net],
      ['Display', vm.state === 'running' ? (vm.hasDisplay ? 'Attached' : 'Not attached') : ''],
      ['Number', vm.vmid > 0 ? String(vm.vmid) : ''],
    ].filter(([, value]) => value);
  });

  const vmTechRows = $derived.by(() => {
    if (!vm) return [];
    const created = formatDate(details?.created);
    const list = [
      ['Source image', vm.image ? [vm.image] : [], true],
      ['Created', created ? [created] : [], false],
      ['ID', [vm.id], true],
    ].filter(([, values]) => values.length);
    return list;
  });

  const rows = $derived(
    [
      ['Type', [KIND[app.kind] || app.kind]],
      [app.items.some((w) => w.vmid) && (many ? 'Numbers' : 'Number'), uniq(app.items.map((w) => w.vmid))],
      [many ? 'Images' : 'Image', uniq(app.items.map((w) => w.image)), true],
      ['Ports', uniq(app.items.flatMap((w) => parsePorts(w.ports).map((p) => p.label)))],
      [app.kind !== 'machine' && (many ? 'Container IDs' : 'Container ID'), app.items.map((w) => (many ? `${w.name}: ` : '') + w.id.split('/').pop().slice(0, 12)), true],
      [`Folders on ${deviceOf(app)?.name ?? 'this Mac'}`, details?.folders ?? [], true],
      ['Created', details?.created ? [formatDate(details.created)] : []],
    ].filter(([name, values]) => name && values.length),
  );
</script>

{#if vm}
  {#if part === 'card' || part === 'all'}
    <div class="vm-box">
      <div class="vm-box-hd"><h2>Virtual machine</h2></div>
      <div class="vm-box-body">
        <dl class="kv-table">
          {#each vmCardRows as [name, value] (name)}
            <dt>{name}</dt>
            <dd>{value}</dd>
          {/each}
        </dl>
      </div>
    </div>
  {/if}
  {#if part === 'technical' || part === 'all'}
    <section class:sec={part === 'all'}>
      <details>
        <summary><Icon name="right" size={14} />Technical details</summary>
        <dl class="vm-kv">
          {#each vmTechRows as [name, values, mono] (name)}
            <dt>{name}</dt>
            <dd class:mono>{#each values as v (v)}<div>{v}</div>{/each}</dd>
          {/each}
        </dl>
      </details>
    </section>
  {/if}
{:else}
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
{/if}

<style>
  .vm-box {
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }
  .vm-box-hd {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 16px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  .vm-box-hd h2 {
    margin: 0;
    font-size: 13px;
    font-weight: 600;
  }
  .vm-box-body {
    padding: 4px 16px;
  }
  .kv-table {
    display: grid;
    grid-template-columns: 120px minmax(0, 1fr);
    gap: 0;
    margin: 0;
  }
  .kv-table dt,
  .kv-table dd {
    padding: 8px 0;
    border-bottom: 1px solid var(--box-head-border);
    margin: 0;
  }
  .kv-table dt {
    color: var(--text-3);
    font-size: 13px;
  }
  .kv-table dd {
    color: var(--text);
    font-size: 13px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .kv-table dt:last-of-type,
  .kv-table dd:last-of-type {
    border-bottom: 0;
  }
  dl:not(.kv-table) {
    display: grid;
    grid-template-columns: 152px minmax(0, 1fr);
    gap: 8px 16px;
    margin: 8px 0 0;
  }
  dl.vm-kv {
    grid-template-columns: 110px minmax(0, 1fr);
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
    dl:not(.kv-table) {
      grid-template-columns: 120px minmax(0, 1fr);
    }
    dl.vm-kv {
      grid-template-columns: minmax(0, 1fr);
      gap: 0;
    }
    dl.vm-kv dd {
      margin-bottom: 12px;
    }
  }
</style>

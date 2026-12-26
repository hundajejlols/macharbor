<script>
  import { RANGES } from '../../lib/chart.js';
  import { prefs } from '../../lib/prefs.svelte.js';
  import { link } from '../../lib/router.svelte.js';
  import Dialog from '../Dialog.svelte';
  import Row from './Row.svelte';
  import Segments from './Segments.svelte';
  import Switch from './Switch.svelte';

  let { s } = $props();
  let asking = $state(false);

  const THEMES = [
    { value: 'system', label: 'System' },
    { value: 'light', label: 'Light' },
    { value: 'dark', label: 'Dark' },
  ];
  const TASKS = [
    { value: false, label: 'Closed' },
    { value: true, label: 'Open' },
  ];

  function keep(name, value, row) {
    prefs[name] = value;
    s.mark(row);
  }

  const autostart = (on) => s.save('autostart', { autostart: on });
</script>

<section class="group">
  <h2>Look</h2>
  <Row {s} id="theme" title="Theme" text="Light, dark, or the same as this device. Kept in this browser.">
    {#snippet control()}<Segments label="Theme" value={prefs.theme} options={THEMES} onchange={(v) => keep('theme', v, 'theme')} />{/snippet}
  </Row>
  <Row {s} id="range" title="Charts show" text="The time range the charts open with. Kept in this browser.">
    {#snippet control()}
      <select class="input" aria-label="Charts show" value={prefs.range} onchange={(e) => keep('range', e.currentTarget.value, 'range')}>
        {#each RANGES as r (r.value)}<option value={r.value}>{r.label}</option>{/each}
      </select>
    {/snippet}
  </Row>
  <Row {s} id="tasks" title="Task log at start" text="The list of what MacHarbor did, at the bottom of the screen. Kept in this browser.">
    {#snippet control()}<Segments label="Task log at start" value={prefs.tasksOpen} options={TASKS} onchange={(v) => keep('tasksOpen', v, 'tasks')} />{/snippet}
  </Row>
</section>

<section class="group">
  <h2>Start</h2>
  <Row {s} id="autostart" title="Start MacHarbor when I log in" text={s.view.autostart === 'other' ? 'Another copy of MacHarbor already starts at login on this Mac, so this one does not.' : 'So the panel is back after the Mac restarts.'}>
    {#snippet control()}
      <Switch
        label="Start MacHarbor when I log in"
        on={s.view.autostart === 'on'}
        disabled={s.busy || ['other', 'unknown'].includes(s.view.autostart)}
        onchange={(on) => (on ? autostart(true) : (asking = true))}
      />
    {/snippet}
  </Row>
  <Row {s} id="apps" title="OrbStack and Tailscale at login" text="This is set together with the other server settings of the Mac.">
    {#snippet control()}<a class="btn" href="/?tab=server" use:link>Open Server</a>{/snippet}
  </Row>
</section>

{#if asking}
  <Dialog title="Stop starting by itself?" onclose={() => (asking = false)}>
    <p class="banner"><span><strong>After the next restart of the Mac the panel does not come back.</strong> From another computer you cannot turn it on again.</span></p>
    <p>It keeps running until then.</p>
    {#snippet buttons()}
      <button class="btn" type="button" onclick={() => (asking = false)}>Cancel</button>
      <button class="btn btn-primary" type="button" onclick={() => ((asking = false), autostart(false))}>Turn off</button>
    {/snippet}
  </Dialog>
{/if}

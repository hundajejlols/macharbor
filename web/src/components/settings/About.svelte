<script>
  import Icon from '../Icon.svelte';
  import Row from './Row.svelte';

  let { s, version } = $props();
  const REPO = 'https://github.com/hundajejlols/macharbor';
</script>

<section class="group">
  <h2>About and help</h2>
  <Row {s} id="about" title="MacHarbor {version.replace(/^v/, '')}" text="Free and open source, MIT license. Names and icons in the app library belong to their projects, which are not connected with MacHarbor.">
    {#snippet control()}
      <a class="btn" href="{REPO}#readme" target="_blank" rel="noreferrer">Documentation<Icon name="external" size={14} /></a>
      <a class="btn" href="{REPO}/issues" target="_blank" rel="noreferrer">Report a problem<Icon name="external" size={14} /></a>
    {/snippet}
  </Row>
  <Row {s} id="export" title="Settings file" text="Your choices in one file. No passwords in it.">
    {#snippet control()}<a class="btn" href="/api/settings/export" download>Download settings</a>{/snippet}
  </Row>
  <Row {s} id="log" title="Logs for a bug report" text={s.view.hasLog ? 'They can contain the names of your apps and addresses of your devices. Read them before you share them.' : 'MacHarbor runs in a terminal, so its log is in that window.'}>
    {#snippet control()}{#if s.view.hasLog}<a class="btn" href="/api/settings/log" download>Download logs</a>{/if}{/snippet}
  </Row>
</section>

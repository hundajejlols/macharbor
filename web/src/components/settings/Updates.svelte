<script>
  import { api, events } from '../../lib/api.js';
  import { releaseURL } from '../../lib/settings.js';
  import { waitForPanel } from '../../lib/setup.js';
  import { badgeText, loadStatus } from '../../lib/update.js';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import Row from './Row.svelte';
  import Switch from './Switch.svelte';

  let { s, version } = $props();

  let status = $state(null); // answer of GET /api/update
  let checked = $state(false); // just now, by this page
  let checking = $state(false);
  let asking = $state(false);
  let restarting = $state(false);
  let late = $state(false);
  let error = $state('');

  const plain = (v) => v.replace(/^v/, '');
  const off = $derived(s.view.updateCheck === null);
  const previous = $derived(s.view.previous);

  const load = () => loadStatus(api).then((x) => (status = x)).catch(() => {});
  load();

  async function check() {
    checking = true;
    checked = false;
    if (await s.run('version', api.checkUpdate)) {
      await load();
      checked = true;
      s.mark('');
      events.dispatchEvent(new Event('update-checked'));
    }
    checking = false;
  }

  async function rollback() {
    error = '';
    restarting = true;
    try {
      await api.rollback(previous);
    } catch (e) {
      error = e.message;
      restarting = false;
      return;
    }
    // The login screen comes with the first answer of the other version.
    late = !(await waitForPanel(api.me, { fresh: true }));
  }
</script>

<section class="group">
  <h2>Updates</h2>
  <Row {s} id="version" title="Version {plain(version)}">
    {#snippet control()}<button class="btn" type="button" disabled={off || checking} onclick={check}>{#if checking}<span class="spinner" aria-hidden="true"></span>Checking…{:else}Check now{/if}</button>{/snippet}
    {#if badgeText(status)}
      <p><strong>{plain(status.latest)} is available.</strong> <button class="linkbtn" type="button" onclick={() => events.dispatchEvent(new Event('update-show'))}>See what is new</button></p>
    {:else if checked}
      <p class="ok" role="status"><Icon name="check" size={14} />You have the newest version. Checked just now.</p>
    {/if}
    {#if off}<p class="hint">MacHarbor was started with --no-update-check, so it does not look for updates.</p>{/if}
    <a href={releaseURL(version)} target="_blank" rel="noreferrer">What changed in this version</a>
  </Row>
  <Row {s} id="daily" title="Check once a day" text="Asks GitHub if there is a newer version. Nothing installs by itself.">
    {#snippet control()}<Switch label="Check once a day" on={Boolean(s.view.updateCheck)} disabled={off || s.busy} onchange={(on) => s.save('daily', { updateCheck: on })} />{/snippet}
  </Row>
  <Row {s} id="previous" title="Previous version" text={previous ? `MacHarbor keeps ${plain(previous)}, the version you had before, in case this one gives you trouble.` : 'After an update MacHarbor keeps the version before it, so you can go back.'}>
    {#snippet control()}{#if previous}<button class="btn" type="button" onclick={() => ((error = ''), (asking = true))}>Go back to {plain(previous)}</button>{/if}{/snippet}
  </Row>
</section>

{#if asking}
  <Dialog title={restarting ? 'Going back' : `Go back to ${plain(previous)}?`} locked={restarting} onclose={() => (asking = false)}>
    {#if late}
      <p class="alert" role="alert">MacHarbor did not answer within a minute. Look at the Mac, then load this page again.</p>
    {:else if restarting}
      <p role="status">MacHarbor restarts into {plain(previous)}. The login page comes by itself.</p>
    {:else}
      <p>MacHarbor {plain(previous)} takes the place of {plain(version)}. Your apps keep running, and you can change back in the same way.</p>
      <p>MacHarbor restarts. It takes a few seconds and you log in again.</p>
    {/if}
    {#if error}<p class="alert" role="alert">{error}</p>{/if}
    {#snippet buttons()}
      {#if !restarting}
        <button class="btn" type="button" onclick={() => (asking = false)}>Cancel</button>
        <button class="btn btn-primary" type="button" onclick={rollback}>Go back and restart</button>
      {/if}
    {/snippet}
  </Dialog>
{/if}

<style>
  .ok {
    display: flex;
    align-items: center;
    gap: 4px;
    color: var(--success);
    font-size: 12px;
    font-weight: 600;
  }
  .linkbtn {
    padding: 0;
    border: 0;
    background: none;
    color: var(--link);
    font: inherit;
    cursor: pointer;
  }
  .linkbtn:hover {
    text-decoration: underline;
  }
</style>

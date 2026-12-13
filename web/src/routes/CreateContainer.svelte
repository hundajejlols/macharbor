<script>
  import Box from '../components/Box.svelte';
  import CreateShell from '../components/CreateShell.svelte';
  import ConsoleLoginFields from '../components/ConsoleLoginFields.svelte';
  import FormFooter from '../components/FormFooter.svelte';
  import RowsEditor from '../components/RowsEditor.svelte';
  import { api } from '../lib/api.js';
  import { NAME_HINT, NAME_PATTERN, buildSpec, consoleLoginError } from '../lib/forms.js';
  import { refresh } from '../lib/live.svelte.js';
  import { detailHref } from '../lib/match.js';
  import { notify } from '../lib/notices.svelte.js';
  import { navigate } from '../lib/router.svelte.js';

  let name = $state('');
  let image = $state('');
  let restart = $state('unless-stopped');
  let ports = $state([{ value: '' }]);
  let env = $state([]);
  let volumes = $state([]);
  let consoleUser = $state('');
  let consolePassword = $state('');
  let consoleRepeat = $state('');
  const loginError = $derived(consoleLoginError({ user: consoleUser, password: consolePassword, repeat: consoleRepeat }));
  let busy = $state(false);
  let error = $state('');

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    const out = buildSpec({ name, image, restart, ports, env, volumes });
    if (out.error) {
      error = out.error;
      return;
    }
    busy = true;
    error = '';
    try {
      const { id } = await api.createContainer(out.spec, { user: consoleUser, password: consolePassword });
      notify(`Created container ${out.spec.name}`, 'success');
      await refresh();
      navigate(detailHref(id));
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<CreateShell title="New container" tabs current="container">
  <form class="form" onsubmit={submit} novalidate>
    <Box title="Container from an image">
      <div class="body">
        <fieldset disabled={busy}>
          <div class="grid2">
            <div class="field">
              <label for="c-name">Name</label>
              <input id="c-name" class="input mono" bind:value={name} required pattern={NAME_PATTERN} placeholder="jellyfin" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="c-name-hint" />
              <p id="c-name-hint" class="hint">{NAME_HINT}</p>
            </div>
            <div class="field">
              <label for="c-image">Image</label>
              <input id="c-image" class="input mono" bind:value={image} required placeholder="jellyfin/jellyfin:latest" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="c-image-hint" />
              <p id="c-image-hint" class="hint">From Docker Hub or another registry.</p>
            </div>
          </div>
          <div class="field restart">
            <label for="c-restart">Automatic restart</label>
            <select id="c-restart" class="input" bind:value={restart}>
              <option value="unless-stopped">Always, unless stopped manually</option>
              <option value="always">Always</option>
              <option value="on-failure">Only on failure</option>
              <option value="no">Never</option>
            </select>
          </div>
        </fieldset>
        <RowsEditor bind:rows={ports} legend="Ports" hint="host:container, e.g. 8096:8096" addLabel="Add port" columns={[{ key: 'value', label: 'Port', placeholder: '8080:80' }]} disabled={busy} />
        <RowsEditor bind:rows={env} legend="Environment variables" addLabel="Add variable" columns={[{ key: 'key', label: 'Variable name', placeholder: 'TZ' }, { key: 'value', label: 'Variable value', placeholder: 'UTC' }]} disabled={busy} />
        <RowsEditor bind:rows={volumes} legend="Volumes" hint="/path/on/the/Mac:/path/in/the/container" addLabel="Add volume" columns={[{ key: 'value', label: 'Volume', placeholder: '/Users/me/media:/media' }]} disabled={busy} />
        <ConsoleLoginFields bind:user={consoleUser} bind:password={consolePassword} bind:repeat={consoleRepeat} prefix="c" disabled={busy} />
        <FormFooter {busy} {error} label="Create container" disabled={!name || !image || !!loginError} />
      </div>
    </Box>
  </form>
</CreateShell>

<style>
  .body {
    display: grid;
    gap: var(--sp-4);
    padding: 4px 2px 2px;
  }
  fieldset {
    display: grid;
    gap: var(--sp-4);
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  .grid2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--sp-4);
  }
  .restart {
    max-width: 22rem;
  }
  @media (max-width: 640px) {
    .grid2 {
      grid-template-columns: 1fr;
    }
  }
</style>

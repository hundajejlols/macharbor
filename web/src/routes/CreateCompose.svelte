<script>
  import Box from '../components/Box.svelte';
  import CreateShell from '../components/CreateShell.svelte';
  import ConsoleLoginFields from '../components/ConsoleLoginFields.svelte';
  import FormFooter from '../components/FormFooter.svelte';
  import { api } from '../lib/api.js';
  import { NAME_HINT, NAME_PATTERN, consoleLoginError, validName } from '../lib/forms.js';
  import { refresh } from '../lib/live.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import { navigate } from '../lib/router.svelte.js';

  const example = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
    restart: unless-stopped
`;
  let project = $state('');
  let yaml = $state('');
  let consoleUser = $state('');
  let consolePassword = $state('');
  let consoleRepeat = $state('');
  const loginError = $derived(consoleLoginError({ user: consoleUser, password: consolePassword, repeat: consoleRepeat }));
  let busy = $state(false);
  let error = $state('');

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    const p = project.trim();
    if (!validName(p)) {
      error = `Invalid project name. ${NAME_HINT}`;
      return;
    }
    if (!yaml.trim()) {
      error = 'Paste the contents of the Compose file.';
      return;
    }
    busy = true;
    error = '';
    try {
      await api.createCompose(p, yaml, { user: consoleUser, password: consolePassword });
      notify(`Started project ${p}`, 'success');
      await refresh();
      navigate('/');
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<CreateShell title="New Compose project" tabs current="compose">
  <form class="form" onsubmit={submit} novalidate>
    <Box title="Compose project">
      <div class="body">
        <fieldset disabled={busy}>
          <div class="field name">
            <label for="p-name">Project name</label>
            <input id="p-name" class="input mono" bind:value={project} required pattern={NAME_PATTERN} placeholder="media" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="p-name-hint" />
            <p id="p-name-hint" class="hint">{NAME_HINT}</p>
          </div>
          <div class="field">
            <label for="p-yaml">Compose file (YAML)</label>
            <textarea id="p-yaml" class="input" rows="16" bind:value={yaml} placeholder={example} spellcheck="false" autocapitalize="off" required></textarea>
            <p class="hint">The contents of <span class="mono">compose.yaml</span>. Its containers appear in the list, grouped under the project name.</p>
          </div>
        </fieldset>
        <ConsoleLoginFields bind:user={consoleUser} bind:password={consolePassword} bind:repeat={consoleRepeat} prefix="p" disabled={busy} />
        <FormFooter {busy} {error} label="Start project" disabled={!project || !yaml.trim() || !!loginError} />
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
  .name {
    max-width: 22rem;
  }
</style>

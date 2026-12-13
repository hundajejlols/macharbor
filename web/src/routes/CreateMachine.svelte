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

  const NICE = { alpine: 'Alpine', arch: 'Arch Linux', debian: 'Debian', fedora: 'Fedora', ubuntu: 'Ubuntu' };
  let distros = $state([]);
  let distrosState = $state('loading'); // loading | ok | error
  let distrosError = $state('');
  let distro = $state('');
  let name = $state('');
  let consoleUser = $state('');
  let consolePassword = $state('');
  let consoleRepeat = $state('');
  const loginError = $derived(consoleLoginError({ user: consoleUser, password: consolePassword, repeat: consoleRepeat }));
  let busy = $state(false);
  let error = $state('');

  async function loadDistros() {
    distrosState = 'loading';
    try {
      distros = await api.distros();
      if (!distro) distro = distros.includes('ubuntu') ? 'ubuntu' : distros[0] || '';
      distrosState = 'ok';
    } catch (e) {
      distrosError = e.message;
      distrosState = 'error';
    }
  }
  loadDistros();

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    const n = name.trim();
    if (!validName(n)) {
      error = `Invalid name. ${NAME_HINT}`;
      return;
    }
    busy = true;
    error = '';
    try {
      await api.createMachine(distro, n, { user: consoleUser, password: consolePassword });
      notify(`Created machine ${n}`, 'success');
      await refresh();
      navigate('/');
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<CreateShell title="New Linux machine">
  <form class="form" onsubmit={submit} novalidate>
    <Box title="Linux machine">
      <div class="body">
        <fieldset disabled={busy}>
          <div class="field">
            <label for="m-distro">Distribution</label>
            {#if distrosState === 'loading'}
              <p class="hint" role="status">Loading distributions…</p>
            {:else if distrosState === 'error'}
              <p class="alert" role="alert"><strong>Could not fetch the list:</strong> {distrosError} <button class="btn btn-ghost" type="button" onclick={loadDistros}>Try again</button></p>
            {:else}
              <select id="m-distro" class="input" bind:value={distro} required>
                {#each distros as d (d)}<option value={d}>{NICE[d] || d}</option>{/each}
              </select>
            {/if}
          </div>
          <div class="field">
            <label for="m-name">Name</label>
            <input id="m-name" class="input mono" bind:value={name} required pattern={NAME_PATTERN} placeholder="ubuntu-dev" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="m-name-hint" />
            <p id="m-name-hint" class="hint">{NAME_HINT}</p>
          </div>
        </fieldset>
        <ConsoleLoginFields bind:user={consoleUser} bind:password={consolePassword} bind:repeat={consoleRepeat} prefix="m" disabled={busy} />
        <FormFooter {busy} {error} label="Create machine" busyText="Downloading the system image can take a few minutes…" disabled={!name || !distro || distrosState !== 'ok' || !!loginError} />
      </div>
    </Box>
  </form>
</CreateShell>

<style>
  .form {
    max-width: 30rem;
  }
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
</style>

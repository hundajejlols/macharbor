<script>
  import { tick } from 'svelte';
  import ConsoleLoginFields from '../components/ConsoleLoginFields.svelte';
  import CreateShell from '../components/CreateShell.svelte';
  import DevicePick from '../components/DevicePick.svelte';
  import FieldError from '../components/FieldError.svelte';
  import Icon from '../components/Icon.svelte';
  import PairRows from '../components/PairRows.svelte';
  import { api } from '../lib/api.js';
  import { inDevice } from '../lib/devices.js';
  import { checkContainer, portErrorRow } from '../lib/forms.js';
  import { live, macName, refresh } from '../lib/live.svelte.js';
  import { detailHref } from '../lib/match.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link, navigate, router } from '../lib/router.svelte.js';

  let device = $state(''); // where it goes, '' is the Mac
  const target = $derived(live.devices.find((d) => d.id === device));
  // Said on the buttons and fields, once there is a choice.
  const place = $derived(live.devices.length ? (target?.name ?? macName()) : '');
  const onPlace = $derived(target ? target.name : 'this Mac');

  let image = $state('');
  let name = $state('');
  let restart = $state('unless-stopped');
  let ports = $state([{ mac: '', app: '' }]);
  let folders = $state([]);
  let vars = $state([]);
  let login = $state({ user: '', password: '', repeat: '' });
  let loginOpen = $state(false);

  const NO_LOGIN = { user: '', password: '', repeat: '' };

  let tried = $state(false); // errors show up after the first attempt
  let refused = $state({}); // what the server said about a field
  let busy = $state(false);
  let error = $state('');

  const checked = $derived(checkContainer({ image, name, restart, ports, folders, vars, login: target ? NO_LOGIN : login }, target ? target.workloads : live.workloads, !!target));
  const errors = $derived(tried ? { ...refused, ...checked.errors } : {});

  // A changed port makes the answer of the server about it old.
  $effect(() => {
    JSON.stringify(ports), device;
    refused = {};
  });

  async function showFirstError(found) {
    const [first] = Object.keys(found);
    if (first.startsWith('c-')) loginOpen = true;
    await tick();
    document.getElementById(first)?.focus();
  }

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    tried = true;
    error = '';
    if (Object.keys(checked.errors).length) return showFirstError(checked.errors);
    const { spec, console } = checked;
    busy = true;
    try {
      const { id } = await api.createContainer(spec, console, device);
      notify(`Created container ${spec.name}${target ? ` on ${target.name}` : ''}`, 'success');
      tried = false; // the name now belongs to the new container
      await refresh(device);
      navigate(detailHref(inDevice(device, id)));
    } catch (err) {
      busy = false;
      if (err.field === 'ports') {
        refused = { [`port-${portErrorRow(ports, err.message)}-mac`]: err.message };
        showFirstError(refused);
      } else error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<CreateShell title="New container">
  <form onsubmit={submit} novalidate>
    <DevicePick bind:value={device} wanted={router.on} disabled={busy} />
    <fieldset disabled={busy}>
      <div class="field">
        <label for="image">Image</label>
        <input id="image" class="input mono" bind:value={image} placeholder="example/recipes:latest" autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={errors.image ? 'true' : undefined} aria-describedby={errors.image ? 'image-e' : 'image-hint'} />
        <FieldError id="image-e" text={errors.image} />
        {#if !errors.image}<p id="image-hint" class="hint">From Docker Hub or another registry.{target ? ` It must be built for ${target.info?.arch === 'amd64' ? 'x86 (amd64)' : 'ARM (arm64)'}.` : ''}</p>{/if}
      </div>
      <div class="field">
        <label for="name">Name</label>
        <input id="name" class="input" bind:value={name} autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={errors.name ? 'true' : undefined} aria-describedby={errors.name ? 'name-e' : undefined} />
        <FieldError id="name-e" text={errors.name} />
      </div>
    </fieldset>
    <PairRows bind:rows={ports} name="port" legend="Ports" addLabel="Add port" {errors} disabled={busy} columns={[{ key: 'mac', label: `On ${onPlace}`, placeholder: '8096' }, { key: 'app', label: 'In the container', placeholder: '8096' }]} />
    <PairRows bind:rows={folders} name="folder" legend="Folders" addLabel="Add folder" {errors} disabled={busy} hint={folders.length ? 'A plain name, like recipes, makes a Docker volume instead of a folder.' : ''} columns={[{ key: 'mac', label: `Folder on ${onPlace}`, placeholder: target ? '/srv/recipes' : '~/recipes', mono: true }, { key: 'app', label: 'Folder in the container', placeholder: '/data', mono: true }]} />
    <PairRows bind:rows={vars} name="var" legend="Variables" addLabel="Add variable" {errors} disabled={busy} columns={[{ key: 'name', label: 'Name', placeholder: 'TZ', mono: true }, { key: 'value', label: 'Value', placeholder: 'UTC', mono: true }]} />
    <div class="field">
      <label for="restart">Restart</label>
      <select id="restart" class="input" bind:value={restart} disabled={busy}>
        <option value="unless-stopped">Always, unless stopped manually</option>
        <option value="always">Always</option>
        <option value="on-failure">Only on failure</option>
        <option value="no">Never</option>
      </select>
    </div>
    {#if !target}<details bind:open={loginOpen}>
      <summary><Icon name="right" size={14} />Console login (optional)</summary>
      <p class="hint">Without it, the console asks for your panel login. You can set it later.</p>
      <ConsoleLoginFields bind:user={login.user} bind:password={login.password} bind:repeat={login.repeat} prefix="c" disabled={busy} optional {errors} />
    </details>{/if}
    {#if error}<p class="alert" role="alert"><strong>Could not create:</strong> {error}</p>{/if}
    <div class="foot">
      <button class="btn btn-primary" type="submit" disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span>Creating…{:else}Create container{place ? ` on ${place}` : ''}{/if}</button>
      <a class="btn" href="/" use:link>Cancel</a>
      {#if busy}<p class="hint" role="status">Pulling the image can take a few minutes…</p>{/if}
    </div>
  </form>
</CreateShell>

<style>
  form,
  fieldset {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 24px;
    max-width: 640px;
    min-width: 0;
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: 0;
  }
  .field {
    gap: 4px;
  }
  details .hint {
    margin-bottom: 12px;
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
  }
</style>

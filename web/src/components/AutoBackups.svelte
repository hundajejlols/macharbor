<script>
  // The switch of the daily run, its time and how many backups stay, and how
  // the last run went.
  import { autoSummary } from '../lib/backups.js';
  import { setAutoBackup } from '../lib/backups.svelte.js';
  import { notify } from '../lib/notices.svelte.js';
  import Box from './Box.svelte';

  let { auto } = $props();
  // The user's changes until they are saved; the page is refreshed meanwhile.
  let draft = $state({});
  let saving = $state(false);
  let error = $state('');
  const enabled = $derived(draft.enabled ?? auto.enabled);
  const time = $derived(draft.time ?? auto.time);
  const keep = $derived(draft.keep === undefined ? auto.keep : draft.keep);
  const changed = $derived(enabled !== auto.enabled || (enabled && (time !== auto.time || keep !== auto.keep)));
  const summary = $derived(autoSummary(auto));
  const last = $derived(auto.last);
  const date = (s) => new Date(s).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' });

  async function save(e) {
    e.preventDefault();
    if (saving) return;
    saving = true;
    error = '';
    try {
      await setAutoBackup({ enabled, time: time || auto.time, keep: keep ?? auto.keep });
      notify(enabled ? 'Automatic backups are on' : 'Automatic backups are off', 'success');
      draft = {};
    } catch (err) {
      error = err.message;
    } finally {
      saving = false;
    }
  }
</script>

<Box title="Automatic backups" meta={auto.enabled ? '' : 'off'} wide>
  <form onsubmit={save}>
    <label class="switch">
      <input type="checkbox" checked={enabled} onchange={(e) => (draft.enabled = e.currentTarget.checked)} disabled={saving} />
      <span>Back up everything that is running, every day</span>
    </label>
    {#if enabled}
      <div class="line">
        <label for="auto-time">at</label>
        <input id="auto-time" class="input" type="time" required value={time} oninput={(e) => (draft.time = e.currentTarget.value)} disabled={saving} />
        <label for="auto-keep">and keep the last</label>
        <input
          id="auto-keep"
          class="input num"
          type="number"
          min="1"
          max="365"
          required
          value={keep}
          oninput={(e) => (draft.keep = e.currentTarget.value === '' ? null : e.currentTarget.valueAsNumber)}
          disabled={saving}
        />
        <span>of each</span>
      </div>
      <p class="hint">
        Each app stops while it is copied and starts again by itself. Each backup is a full copy, so watch the free space. Folders are
        copied as you last chose them in “Back up now”. Backups made by hand are never deleted.
      </p>
    {/if}
    {#if changed}
      <div class="line">
        <button class="btn btn-primary" type="submit" disabled={saving}>{#if saving}<span class="spinner" aria-hidden="true"></span>{/if}Save</button>
        <button class="btn" type="button" onclick={() => { draft = {}; error = ''; }} disabled={saving}>Cancel</button>
      </div>
    {/if}
    {#if error}<p class="alert" role="alert">{error}</p>{/if}
  </form>
  {#if auto.enabled || last}
    <dl>
      {#if auto.enabled && auto.problem}
        <dt>Next</dt>
        <dd class="warn">Waiting: {auto.problem}</dd>
      {:else if auto.next}
        <dt>Next</dt>
        <dd>{date(auto.next)}</dd>
      {/if}
      {#if summary}
        <dt>Last</dt>
        <dd>
          {auto.running ? summary : `${date(last.started)}: ${summary}`}
          {#if last.problems.length}
            <ul>
              {#each last.problems as p, i (i)}<li><strong>{p.name}</strong>: {p.error}</li>{/each}
            </ul>
          {/if}
        </dd>
      {/if}
    </dl>
  {/if}
</Box>

<style>
  form {
    display: grid;
    gap: var(--sp-3);
    font-size: 12.5px;
  }
  .switch {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    cursor: pointer;
    justify-self: start;
  }
  .switch input {
    margin: 0;
    accent-color: var(--accent);
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--sp-2);
  }
  #auto-time {
    width: 7rem;
  }
  #auto-keep {
    width: 4.5rem;
  }
  dl {
    display: grid;
    grid-template-columns: 3rem minmax(0, 1fr);
    gap: 4px var(--sp-2);
    margin: 10px 0 0;
    font-size: 12.5px;
  }
  dt {
    color: var(--text-3);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .warn {
    color: var(--warn);
  }
  ul {
    margin: 4px 0 0;
    padding-left: 1.2rem;
  }
</style>

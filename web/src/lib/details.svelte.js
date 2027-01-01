// Facts about an app that the live list leaves out: when it was created and
// started, and its folders.
import { api } from './api.js';
import { deviceOf } from './live.svelte.js';
import { backups } from './backups.svelte.js';
import { pending } from './workload-actions.svelte.js';

// watchDetails reads them for the app that get() returns, and again when one of
// its containers changes, or an action on it or a backup ends: those restart
// containers faster than the live list notices. Call it while a component is
// set up; value is null while nothing is known.
export function watchDetails(get) {
  let value = $state(null);
  const key = $derived.by(() => {
    const app = get();
    if (!app || app.kind === 'machine') return '';
    return JSON.stringify([app.kind, app.kind === 'compose' ? app.ref : app.items[0].id, app.items.map((w) => [w.id, w.state]), pending[app.id] || '', backups.list?.job?.state || '', deviceOf(app)?.link || '']);
  });
  $effect(() => {
    if (!key) {
      value = null;
      return;
    }
    const [kind, ref] = JSON.parse(key);
    let current = true;
    (kind === 'compose' ? api.project(ref) : api.details(ref)).then(
      (d) => current && (value = d),
      () => current && (value = null), // the page works without them
    );
    return () => (current = false);
  });
  return {
    get value() {
      return value;
    },
  };
}

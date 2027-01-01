// Logic of the backup dialogs and the Backups page.

// backupTarget is what a backup of workload w covers: a container of a Compose
// project stands for the whole project.
export function backupTarget(w) {
  if (w.kind === 'container' && w.composeProject) return { kind: 'compose', name: w.composeProject };
  // Two engines may have a VM of the same name.
  return { kind: w.kind === 'vm' ? w.engine : w.kind, name: w.name };
}

export function isVM(kind) {
  return kind === 'tart' || kind === 'qemu';
}

export function canBackUp(w) {
  if (w?.device) return false; // not yet
  return w?.kind === 'container' || w?.kind === 'machine' || w?.kind === 'vm';
}

// exists tells whether the object of a backup is still there.
export function exists(backup, workloads) {
  return workloads.some((w) => {
    const t = backupTarget(w);
    return t.kind === backup.kind && t.name === backup.name;
  });
}

export const BACKUP_KIND = { container: 'container', compose: 'Compose project', machine: 'Linux machine', tart: 'Tart VM', qemu: 'QEMU VM' };

export function defaultInclude(plan) {
  return plan.folders.filter((f) => f.selected).map((f) => f.path);
}

// planBytes adds up what would be copied; atLeast: a size is not complete.
export function planBytes(plan, include) {
  const picked = plan.folders.filter((f) => include.includes(f.path));
  return {
    bytes: picked.reduce((sum, f) => sum + f.bytes, plan.appBytes),
    atLeast: picked.some((f) => !f.known),
  };
}

export function jobPercent(job) {
  if (!(job.total > 0)) return null;
  return Math.min(100, Math.round((job.done / job.total) * 100));
}

export function jobTitle(job) {
  if (job.action === 'backup') return `Backing up “${job.name}”`;
  return `Restoring “${job.name}”` + (job.action === 'copy' ? ' as a copy' : '');
}

// finishedNotice is the notification for a job that ended since the last look,
// or null.
export function finishedNotice(before, now) {
  if (!before || !now || now.state === 'running') return null;
  if (before.seq === now.seq && before.state !== 'running') return null;
  const name = `“${now.name}”`;
  const backup = now.action === 'backup';
  if (now.state === 'canceled') return { kind: 'info', text: `Canceled the ${backup ? 'backup' : 'restore'} of ${name}` };
  if (now.state === 'failed') return { kind: 'error', text: `Could not ${backup ? 'back up' : 'restore'} ${name}: ${now.error}` };
  if (backup) return { kind: 'success', text: `Backed up ${name}` };
  return { kind: 'success', text: `Restored ${name}` + (now.action === 'copy' ? ` as “${now.result}”` : '') };
}

export const TRIGGER_LABEL = { auto: 'automatic', 'before-restore': 'made before a restore' };

const count = (n, what) => `${n} ${what}${n === 1 ? '' : 's'}`;

// autoSummary says how the last daily run went; '' when there was none.
export function autoSummary({ running, last }) {
  if (running) return 'Running now';
  if (!last) return '';
  if (!last.finished) return 'interrupted, because MacHarbor was stopped';
  if (last.canceled) return `canceled after ${count(last.done, 'backup')}`;
  const problems = last.problems.length;
  if (last.done === 0 && problems === 0) return 'nothing was running';
  return `${last.done} backed up` + (problems ? `, ${count(problems, 'problem')}` : '');
}

// appHistory lists the backups of one app, newest first: { when, backup }, and
// { when, label, error } for the last daily run when it did not back up the app.
// Older failures are not stored.
export function appHistory(list, { kind, name }) {
  if (!list) return [];
  const mine = (x) => x.kind === kind && x.name === name;
  const out = list.backups.filter(mine).map((backup) => ({ when: backup.created, backup }));
  const last = list.auto.last;
  for (const p of last?.problems ?? []) {
    // Runs saved by 0.3.0 do not say whether the app was backed up.
    if (mine(p) && p.outcome !== 'backedUp') out.push({ when: last.started, label: p.outcome === 'missed' ? 'Failed' : 'Problem', error: p.error });
  }
  return out.sort((a, b) => new Date(b.when) - new Date(a.when));
}

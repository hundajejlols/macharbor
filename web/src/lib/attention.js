// The warning on the overview about the daily backup.

const DAY = 24 * 60 * 60 * 1000;

// problems of the last daily run that still matter: the run is over, and the
// app was not backed up since.
function openProblems(list, outcome) {
  const auto = list?.auto;
  if (!auto?.enabled || auto.running || !auto.last) return [];
  const again = (p) => list.backups.some((b) => b.name === p.name && b.kind === p.kind && new Date(b.created) > new Date(auto.last.started));
  return auto.last.problems.filter((p) => (p.outcome || '') === outcome && !again(p));
}

export const missedBackups = (list) => openProblems(list, 'missed');

export function whenText(started, now = new Date()) {
  const d = new Date(started);
  const night = d.getHours() >= 20 || d.getHours() < 6;
  if (night && now - d < DAY) return 'last night';
  const day = d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' });
  return `on ${day}, ${d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })}`;
}

// backupAttention is { title, text } for the warning, or null.
export function backupAttention(list, now = new Date()) {
  const missed = missedBackups(list);
  if (missed.length) {
    const when = whenText(list.auto.last.started, now);
    if (missed.length > 1) return { title: `${missed.length} apps were not backed up ${when}.`, text: '' };
    return { title: `${missed[0].name} was not backed up ${when}.`, text: missed[0].error };
  }
  if (list?.auto?.enabled && list.auto.problem) return { title: 'The automatic backup is waiting.', text: list.auto.problem };
  // Runs saved by 0.3.0 do not say whether the app was backed up.
  const [unknown] = openProblems(list, '');
  return unknown ? { title: `The last automatic backup reported a problem with ${unknown.name}.`, text: unknown.error } : null;
}

// Resource tree model: workloads grouped by kind, sorted and filtered.
import { KIND_LABEL } from './format.js';
import { detailHref } from './match.js';

// Group order; unknown kinds go to "other" (Other), always last.
const GROUPS = [
  { kind: 'container', label: 'Containers' },
  { kind: 'machine', label: 'Linux machines' },
  { kind: 'vm', label: KIND_LABEL.vm },
  { kind: 'other', label: 'Other' },
];

export function matchesQuery(w, query) {
  const q = (query || '').trim().toLowerCase();
  if (!q) return true;
  return [w.name, w.image, w.composeProject].some((s) => s && String(s).toLowerCase().includes(q));
}

// buildTree(workloads, query) → { kinds: [{ kind, label, items: [{ id, name, state, href }] }] }.
// Empty groups are omitted; items are sorted by name (en-GB collation).
export function buildTree(workloads, query) {
  const byKind = new Map(GROUPS.map((g) => [g.kind, []]));
  for (const w of workloads || []) {
    if (!matchesQuery(w, query)) continue;
    const bucket = byKind.has(w.kind) ? w.kind : 'other';
    byKind.get(bucket).push({ id: w.id, name: w.name, state: w.state, href: detailHref(w.id) });
  }
  const kinds = [];
  for (const g of GROUPS) {
    const items = byKind.get(g.kind);
    if (items.length === 0) continue;
    items.sort((a, b) => (a.name || '').localeCompare(b.name || '', 'en-GB'));
    kinds.push({ kind: g.kind, label: g.label, items });
  }
  return { kinds };
}

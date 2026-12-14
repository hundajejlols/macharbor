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

export function workloadLabel(w) {
  if (!w) return '';
  return w.vmid > 0 ? `${w.vmid} (${w.name || ''})` : w.name || '';
}

export function compareWorkloads(a, b) {
  const av = a?.vmid > 0 ? a.vmid : 0;
  const bv = b?.vmid > 0 ? b.vmid : 0;
  if (av !== bv) {
    if (av === 0) return 1;
    if (bv === 0) return -1;
    return av - bv;
  }
  return (a?.name || '').localeCompare(b?.name || '', 'en-GB');
}

export function matchesQuery(w, query) {
  const q = (query || '').trim().toLowerCase();
  if (!q) return true;
  const vmid = w.vmid > 0 ? String(w.vmid) : '';
  return [vmid, w.name, w.image, w.composeProject].some((s) => s && String(s).toLowerCase().includes(q));
}

// buildTree(workloads, query) → { kinds: [{ kind, label, items: [{ id, vmid, name, state, href }] }] }.
// Empty groups are omitted; items are sorted by vmid ascending, then name (en-GB collation).
export function buildTree(workloads, query) {
  const byKind = new Map(GROUPS.map((g) => [g.kind, []]));
  for (const w of workloads || []) {
    if (!matchesQuery(w, query)) continue;
    const bucket = byKind.has(w.kind) ? w.kind : 'other';
    byKind.get(bucket).push({ id: w.id, vmid: w.vmid || 0, name: w.name, state: w.state, href: detailHref(w.id) });
  }
  const kinds = [];
  for (const g of GROUPS) {
    const items = byKind.get(g.kind);
    if (items.length === 0) continue;
    items.sort(compareWorkloads);
    kinds.push({ kind: g.kind, label: g.label, items });
  }
  return { kinds };
}

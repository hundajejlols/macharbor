import { describe, expect, it } from 'vitest';
import { buildTree, compareWorkloads, matchesQuery, workloadLabel } from './tree.js';

const w = (id, name, kind, extra = {}) => ({ id, name, kind, state: 'running', image: '', composeProject: '', ...extra });

describe('buildTree', () => {
  const list = [
    w('c2', 'nginx', 'container', { image: 'nginx:alpine' }),
    w('m1', 'debian-dev', 'machine', { state: 'stopped', image: 'debian' }),
    w('c1', 'Jellyfin', 'container', { image: 'jellyfin/jellyfin', composeProject: 'media' }),
    w('c3', 'éclair', 'container'),
    w('c4', 'zeta', 'container'),
  ];

  it('groups containers before Linux machines and sorts by name (en-GB collation)', () => {
    const t = buildTree(list, '');
    expect(t.kinds.map((g) => g.kind)).toEqual(['container', 'machine']);
    expect(t.kinds.map((g) => g.label)).toEqual(['Containers', 'Linux machines']);
    expect(t.kinds[0].items.map((i) => i.name)).toEqual(['éclair', 'Jellyfin', 'nginx', 'zeta']);
  });

  it('maps items to id, vmid, name, state and detail href', () => {
    const t = buildTree([w('a/b c', 'x', 'machine', { state: 'stopped', vmid: 101 }), w('m2', 'y', 'machine')], '');
    expect(t.kinds[0].items).toEqual([
      { id: 'a/b c', vmid: 101, name: 'x', state: 'stopped', href: '/w/a/b%20c' },
      { id: 'm2', vmid: 0, name: 'y', state: 'running', href: '/w/m2' },
    ]);
  });

  it('sorts items within each group by vmid ascending, falling back to name', () => {
    const numbered = [
      w('c1', 'zeta', 'container', { vmid: 102 }),
      w('c2', 'alpha', 'container'),
      w('c3', 'nginx', 'container', { vmid: 100 }),
      w('c4', 'redis', 'container', { vmid: 101 }),
      w('c5', 'beta', 'container', { vmid: 0 }),
    ];
    const t = buildTree(numbered, '');
    expect(t.kinds[0].items.map((i) => i.name)).toEqual(['nginx', 'redis', 'zeta', 'alpha', 'beta']);
  });

  it('matches workloads by numeric vmid without matching 0 for missing vmid', () => {
    const items = [
      w('c1', 'nginx', 'container', { vmid: 101 }),
      w('c2', 'redis', 'container', { vmid: 0 }),
      w('c3', 'caddy', 'container'),
    ];
    expect(buildTree(items, '101').kinds[0].items.map((i) => i.name)).toEqual(['nginx']);
    expect(buildTree([items[1], items[2]], '0')).toEqual({ kinds: [] });
  });

  it('filters case-insensitively by name, image and compose project', () => {
    const names = (q) => buildTree(list, q).kinds.flatMap((g) => g.items.map((i) => i.name));
    expect(names('JELLY')).toEqual(['Jellyfin']);
    expect(names('alpine')).toEqual(['nginx']);
    expect(names('Media')).toEqual(['Jellyfin']);
    expect(names('  debian  ')).toEqual(['debian-dev']);
  });

  it('omits empty groups', () => {
    expect(buildTree(list, 'debian').kinds.map((g) => g.kind)).toEqual(['machine']);
  });

  it('gives kinds: [] for no workloads or no matches', () => {
    expect(buildTree([], '')).toEqual({ kinds: [] });
    expect(buildTree(list, 'no-such-thing')).toEqual({ kinds: [] });
    expect(buildTree(undefined, undefined)).toEqual({ kinds: [] });
  });

  it('puts VM after machines and unknown kinds into "Other" last', () => {
    const t = buildTree([w('o', 'odd', 'weird'), w('v', 'vm1', 'vm'), w('m', 'm1', 'machine'), w('c', 'c1', 'container')], '');
    expect(t.kinds.map((g) => g.kind)).toEqual(['container', 'machine', 'vm', 'other']);
    expect(t.kinds[2].label).toBe('VM');
    expect(t.kinds[3].label).toBe('Other');
    expect(t.kinds[3].items[0].name).toBe('odd');
  });
});

describe('workloadLabel', () => {
  it('formats vmid and name when vmid > 0', () => {
    expect(workloadLabel({ vmid: 101, name: 'nginx' })).toBe('101 (nginx)');
  });

  it('returns plain name when vmid is 0 or undefined', () => {
    expect(workloadLabel({ vmid: 0, name: 'nginx' })).toBe('nginx');
    expect(workloadLabel({ name: 'nginx' })).toBe('nginx');
  });
});

describe('compareWorkloads', () => {
  it('sorts numbered workloads ascending before unnumbered ones (sorted by name en-GB)', () => {
    const items = [
      w('a', 'zeta', 'container'),
      w('b', 'mid', 'container', { vmid: 101 }),
      w('c', 'éclair', 'container', { vmid: 0 }),
      w('d', 'last', 'container', { vmid: 102 }),
      w('e', 'first', 'container', { vmid: 100 }),
      w('f', 'alpha', 'container'),
    ];
    items.sort(compareWorkloads);
    expect(items.map((i) => i.name)).toEqual(['first', 'mid', 'last', 'alpha', 'éclair', 'zeta']);
  });
});

describe('matchesQuery', () => {
  it('matches by numeric vmid when vmid > 0', () => {
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 101 }), '101')).toBe(true);
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 101 }), '102')).toBe(false);
  });

  it('does not match "0" when vmid is 0 or missing', () => {
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 0 }), '0')).toBe(false);
    expect(matchesQuery(w('c2', 'nginx', 'container'), '0')).toBe(false);
  });
});

import { describe, expect, it } from 'vitest';
import { buildTree } from './tree.js';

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

  it('maps items to id, name, state and detail href', () => {
    const t = buildTree([w('a/b c', 'x', 'machine', { state: 'stopped' })], '');
    expect(t.kinds[0].items).toEqual([{ id: 'a/b c', name: 'x', state: 'stopped', href: '/w/a/b%20c' }]);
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

import { describe, expect, it } from 'vitest';
import { compareWorkloads, listRows, matchesQuery } from './tree.js';

const w = (id, name, kind, extra = {}) => ({ id, name, kind, state: 'running', image: '', composeProject: '', ...extra });

describe('listRows', () => {
  const list = [
    w('m1', 'ubuntu-lab', 'machine', { vmid: 102, state: 'stopped' }),
    w('c2', 'photo-box-db', 'container', { vmid: 101, composeProject: 'photos' }),
    w('c1', 'photo-box', 'container', { vmid: 100, composeProject: 'photos' }),
    w('c3', 'notes', 'container'),
  ];
  const at = (name, id) => ({ name, params: { id } });
  const current = (route) => Object.fromEntries(listRows(list, route).map((r) => [r.name, r.current]));

  it('is one list of all kinds, by number and then by name', () => {
    expect(listRows(list, at('overview')).map((r) => [r.vmid, r.name])).toEqual([[100, 'photo-box'], [101, 'photo-box-db'], [102, 'ubuntu-lab'], [0, 'notes']]);
  });
  it('opens the project of a container, or its own page', () => {
    expect(listRows(list, at('overview')).map((r) => r.href)).toEqual(['/p/photos', '/p/photos', '/w/m1', '/w/c3']);
  });
  it('says the kind and the state in words', () => {
    const [box, , lab] = listRows(list, at('overview'));
    expect(box).toMatchObject({ about: 'Docker container, running', icon: 'box', on: true, note: '' });
    expect(lab).toMatchObject({ about: 'Linux machine, stopped', icon: 'monitor', on: false, note: 'Stopped' });
    expect(listRows([w('x', 'x', 'container', { state: 'paused' })], at('overview'))[0]).toMatchObject({ on: false, note: 'Paused' });
    expect(listRows([w('v1', 'macos-lab', 'vm', { vmid: 115 })], at('overview'))[0]).toMatchObject({
      about: 'Virtual machine, running',
      icon: 'display',
      on: true,
      note: '',
      href: '/w/v1',
    });
    expect(listRows([w('x', 'x', 'odd', { state: 'odd' })], at('overview'))[0]).toMatchObject({ about: 'Object, unknown', icon: 'box', note: 'Unknown' });
  });
  it('marks every container of an open project, and one row for an open container', () => {
    expect(current(at('project', 'photos'))).toEqual({ 'photo-box': 'true', 'photo-box-db': 'true', 'ubuntu-lab': undefined, notes: undefined });
    expect(current(at('detail', 'c2'))).toEqual({ 'photo-box': undefined, 'photo-box-db': 'page', 'ubuntu-lab': undefined, notes: undefined });
  });
  it('does not mix up a container with a project of the same name', () => {
    expect(listRows([w('c9', 'photos', 'container')], at('project', 'photos'))[0].current).toBe(undefined);
  });
  it('is empty without workloads', () => {
    expect(listRows(undefined, at('overview'))).toEqual([]);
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
  it('looks at the name, the image and the project, in any case', () => {
    const app = w('c1', 'Jellyfin', 'container', { image: 'example/media:1', composeProject: 'films' });
    for (const q of ['JELLY', ' media ', 'films', '']) expect(matchesQuery(app, q)).toBe(true);
    expect(matchesQuery(app, 'notes')).toBe(false);
  });

  it('matches by numeric vmid when vmid > 0', () => {
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 101 }), '101')).toBe(true);
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 101 }), '102')).toBe(false);
  });

  it('does not match "0" when vmid is 0 or missing', () => {
    expect(matchesQuery(w('c1', 'nginx', 'container', { vmid: 0 }), '0')).toBe(false);
    expect(matchesQuery(w('c2', 'nginx', 'container'), '0')).toBe(false);
  });

  it('matches VMs by IP address and OS', () => {
    const vm = w('v1', 'mhbtest-box', 'vm', { vmid: 115, ip: '192.0.2.10', os: 'darwin' });
    expect(matchesQuery(vm, '192.0.2.10')).toBe(true);
    expect(matchesQuery(vm, 'darwin')).toBe(true);
    expect(matchesQuery(vm, 'macos')).toBe(true);
    expect(matchesQuery(vm, '192.0.2.99')).toBe(false);
  });
});

import { describe, expect, it } from 'vitest';
import { match, projectHref } from './match.js';

describe('match', () => {
  it('resolves the panel routes', () => {
    expect(match('/')).toEqual({ name: 'overview', params: {} });
    expect(match('/new/container')).toEqual({ name: 'create-container', params: {} });
    expect(match('/new/compose')).toEqual({ name: 'create-compose', params: {} });
    expect(match('/new/machine')).toEqual({ name: 'create-machine', params: {} });
    expect(match('/new/vm')).toEqual({ name: 'create-vm', params: {} });
    expect(match('/w/orbstack/container/abc')).toEqual({ name: 'detail', params: { id: 'orbstack/container/abc' } });
    expect(match('/w/a/b/c%20d')).toEqual({ name: 'detail', params: { id: 'a/b/c d' } });
    expect(match('/settings')).toEqual({ name: 'settings', params: { section: '' } });
    expect(match('/settings/account/')).toEqual({ name: 'settings', params: { section: 'account' } });
    expect(match('/library')).toEqual({ name: 'library', params: { id: '' } });
    expect(match('/library/uptime-kuma/')).toEqual({ name: 'library', params: { id: 'uptime-kuma' } });
    expect(match('/library/a/b').name).toBe('not-found');
    expect(match('/settings/a/b').name).toBe('not-found');
    expect(match('/nope')).toEqual({ name: 'not-found', params: {} });
    expect(match('/w/')).toEqual({ name: 'not-found', params: {} });
  });
});

describe('project pages', () => {
  it('have an address of their own', () => {
    expect(match('/p/photos')).toEqual({ name: 'project', params: { id: 'photos' } });
    expect(match(projectHref('a b/c'))).toEqual({ name: 'project', params: { id: 'a b/c' } });
    for (const p of ['/p', '/p/', '/p/a/b', '/p/%zz']) expect(match(p).name).toBe('not-found');
  });
});

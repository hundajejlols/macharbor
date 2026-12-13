import { describe, expect, it } from 'vitest';
import { match } from './match.js';

describe('match', () => {
  it('resolves the panel routes', () => {
    expect(match('/')).toEqual({ name: 'overview', params: {} });
    expect(match('/new/container')).toEqual({ name: 'create-container', params: {} });
    expect(match('/new/compose')).toEqual({ name: 'create-compose', params: {} });
    expect(match('/new/machine')).toEqual({ name: 'create-machine', params: {} });
    expect(match('/w/orbstack/container/abc')).toEqual({ name: 'detail', params: { id: 'orbstack/container/abc' } });
    expect(match('/w/a/b/c%20d')).toEqual({ name: 'detail', params: { id: 'a/b/c d' } });
    expect(match('/nope')).toEqual({ name: 'not-found', params: {} });
    expect(match('/w/')).toEqual({ name: 'not-found', params: {} });
  });
});

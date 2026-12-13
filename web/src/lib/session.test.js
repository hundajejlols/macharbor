import { describe, expect, it } from 'vitest';
import { createLogout } from './session.js';

describe('createLogout', () => {
  it('stops live data before calling the API and marks the logout as deliberate', async () => {
    const log = [];
    const session = createLogout({
      stopLive: () => log.push('stop'),
      apiLogout: async () => {
        log.push(`api:${session.loggingOut}`);
      },
    });
    expect(session.loggingOut).toBe(false);
    await session.logout();
    expect(log).toEqual(['stop', 'api:true']);
    expect(session.loggingOut).toBe(false);
  });

  it('ignores unauthorized while logging out, but not afterwards', async () => {
    let release;
    const session = createLogout({
      stopLive: () => {},
      apiLogout: () => new Promise((r) => (release = r)),
    });
    const p = session.logout();
    expect(session.isSessionExpiry('app')).toBe(false);
    release();
    await p;
    expect(session.isSessionExpiry('app')).toBe(true);
    expect(session.isSessionExpiry('login')).toBe(false);
  });

  it('swallows API errors (session already gone)', async () => {
    const session = createLogout({
      stopLive: () => {},
      apiLogout: async () => {
        throw Object.assign(new Error('Login required'), { status: 401 });
      },
    });
    await expect(session.logout()).resolves.toBeUndefined();
    expect(session.loggingOut).toBe(false);
  });
});

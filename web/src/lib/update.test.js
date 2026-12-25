import { describe, expect, it, vi } from 'vitest';
import {
  badgeText,
  createWatcher,
  forgetUpdate,
  isRunning,
  loadStatus,
  panelIsStale,
  rememberUpdate,
  requestUpdate,
  safeReleaseURL,
  stepState,
  updatedTo,
  REFRESH_MS,
  STEPS, badgeShort, plainNotes } from './update.js';

// memoryStorage stands in for sessionStorage.
function memoryStorage() {
  const m = new Map();
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
  };
}

const brokenStorage = {
  getItem() {
    throw new Error('denied');
  },
  setItem() {
    throw new Error('denied');
  },
  removeItem() {
    throw new Error('denied');
  },
};

const apiError = (status, message = 'x') => Object.assign(new Error(message), { status });

describe('badgeText', () => {
  it('names the new version when one is available', () => {
    expect(badgeText({ enabled: true, available: true, latest: 'v0.1.5' })).toBe('⬆ 0.1.5 available');
  });

  it('asks for the restart once the new version is installed', () => {
    const status = { enabled: true, available: true, latest: 'v0.1.5' };
    expect(badgeText({ ...status, state: 'installed' })).toBe('⟳ Restart to use 0.1.5');
    expect(badgeText({ ...status, state: 'restarting' })).toBe('⟳ Restarting…');
  });

  it('is empty when there is nothing to show', () => {
    expect(badgeText({ enabled: true, available: false, latest: 'v0.1.5' })).toBe('');
    expect(badgeText({ enabled: false, available: true, latest: 'v0.1.5' })).toBe('');
    expect(badgeText({ enabled: true, available: true })).toBe('');
    expect(badgeText(null)).toBe('');
    expect(badgeText(undefined)).toBe('');
  });
});

describe('safeReleaseURL', () => {
  it('keeps a MacHarbor release page', () => {
    const u = 'https://github.com/hundajejlols/macharbor/releases/tag/v0.1.5';
    expect(safeReleaseURL(u)).toBe(u);
  });

  it('drops anything else', () => {
    expect(safeReleaseURL('javascript:alert(1)')).toBe('');
    expect(safeReleaseURL('https://github.com/someone/macharbor/releases/x')).toBe('');
    expect(safeReleaseURL('http://github.com/hundajejlols/macharbor/releases/x')).toBe('');
    expect(safeReleaseURL('https://github.com/hundajejlols/macharbor/releases.evil.example/x')).toBe('');
    expect(safeReleaseURL(undefined)).toBe('');
    expect(safeReleaseURL(42)).toBe('');
  });
});

describe('REFRESH_MS', () => {
  it('is one hour', () => {
    expect(REFRESH_MS).toBe(60 * 60 * 1000);
  });
});

describe('steps', () => {
  it('lists the steps in order', () => {
    expect(STEPS).toEqual([
      ['downloading', 'Downloading'],
      ['verifying', 'Verifying'],
      ['installing', 'Installing'],
    ]);
  });

  it('marks earlier steps done and later ones to do', () => {
    const at = (state) => STEPS.map(([step]) => stepState({ state }, step));
    expect(at('downloading')).toEqual(['current', 'todo', 'todo']);
    expect(at('installing')).toEqual(['done', 'done', 'current']);
    expect(at('failed')).toEqual(['todo', 'todo', 'todo']);
  });

  it('knows when something is going on; an installed update waits for the user', () => {
    for (const state of ['downloading', 'verifying', 'installing', 'restarting']) expect(isRunning({ state })).toBe(true);
    for (const status of [{ state: 'installed' }, { state: 'failed' }, { state: '' }, {}, null, undefined])
      expect(isRunning(status)).toBe(false);
  });
});

describe('remembered update', () => {
  it('is kept until it is forgotten', () => {
    const storage = memoryStorage();
    expect(updatedTo(storage)).toBe('');
    rememberUpdate('v0.2.1', storage);
    expect(updatedTo(storage)).toBe('0.2.1');
    forgetUpdate(storage);
    expect(updatedTo(storage)).toBe('');
  });

  it('accepts only release tags', () => {
    const storage = memoryStorage();
    for (const tag of ['', undefined, 'v0.2', '0.2.1', 'v0.2.1 <b>', 'v0.2.1-rc.1']) rememberUpdate(tag, storage);
    expect(updatedTo(storage)).toBe('');
    storage.setItem('macharbor.updated', 'anything');
    expect(updatedTo(storage)).toBe('');
  });

  it('ignores a broken storage', () => {
    for (const storage of [brokenStorage, null]) {
      expect(() => rememberUpdate('v0.2.1', storage)).not.toThrow();
      expect(updatedTo(storage)).toBe('');
      expect(() => forgetUpdate(storage)).not.toThrow();
    }
  });
});

describe('panelIsStale', () => {
  it('is true only when the server runs another version than the page was loaded with', () => {
    expect(panelIsStale('v0.2.0', 'v0.2.1')).toBe(true);
    expect(panelIsStale('v0.2.0', 'v0.2.0')).toBe(false);
    expect(panelIsStale('', 'v0.2.0')).toBe(false);
    expect(panelIsStale('v0.2.0', '')).toBe(false);
  });
});

describe('requestUpdate', () => {
  it('starts the update', async () => {
    const api = { startUpdate: vi.fn(async () => ({ state: 'downloading' })) };
    expect(await requestUpdate(api, 'v0.2.1')).toEqual({ state: 'downloading' });
    expect(api.startUpdate).toHaveBeenCalledWith('v0.2.1');
  });

  it('joins an update that another tab started', async () => {
    const api = {
      startUpdate: async () => {
        throw apiError(409, 'An update is already running');
      },
      update: async () => ({ state: 'verifying' }),
    };
    expect(await requestUpdate(api, 'v0.2.1')).toEqual({ state: 'verifying' });
  });

  it('joins an update that another tab has installed', async () => {
    const api = {
      startUpdate: async () => {
        throw apiError(409, 'An update is already running');
      },
      update: async () => ({ state: 'installed' }),
    };
    expect(await requestUpdate(api, 'v0.2.1')).toEqual({ state: 'installed' });
  });

  it('reports other refusals', async () => {
    const api = {
      startUpdate: async () => {
        throw apiError(409, 'This version is no longer offered. Reload the page.');
      },
      update: async () => ({ state: '' }),
    };
    await expect(requestUpdate(api, 'v0.2.1')).rejects.toThrow('no longer offered');
    api.startUpdate = async () => {
      throw apiError(503, 'The server is shutting down');
    };
    await expect(requestUpdate(api, 'v0.2.1')).rejects.toThrow('shutting down');
  });
});

describe('loadStatus', () => {
  it('gives up on a server that accepts the request but never answers', async () => {
    const api = {
      update: ({ signal }) =>
        new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason))),
    };
    await expect(loadStatus(api, 5)).rejects.toThrow();
  });

  it('returns the status', async () => {
    const api = { update: async () => ({ state: 'verifying' }) };
    expect(await loadStatus(api)).toEqual({ state: 'verifying' });
  });
});

describe('createWatcher', () => {
  // setup returns a watcher whose answers come from a list (an Error is
  // thrown), and step(), which lets one poll interval pass.
  function setup(answers) {
    let time = 0;
    let timer = null;
    const seen = { states: [], late: [], waits: [] };
    const storage = memoryStorage();
    const load = vi.fn(async () => {
      const a = answers.length > 1 ? answers.shift() : answers[0];
      if (a instanceof Error) throw a;
      return { latest: 'v0.2.1', state: a };
    });
    const watcher = createWatcher({
      load,
      onstatus: (s) => seen.states.push(s.state),
      onlate: (late) => seen.late.push(late),
      storage,
      now: () => time,
      later: (fn, ms) => {
        seen.waits.push(ms);
        timer = { fn, ms };
        return timer;
      },
      cancel: (t) => {
        if (timer === t) timer = null;
      },
    });
    const step = async () => {
      const t = timer;
      if (!t) return false;
      timer = null;
      time += t.ms;
      await t.fn();
      return true;
    };
    return { watcher, seen, storage, load, step };
  }

  const gone = apiError(0, 'Cannot reach the server');

  it('reports every second until the update ends', async () => {
    const { watcher, seen, step } = setup(['downloading', 'installing', 'failed']);
    watcher.start();
    while (await step());
    expect(seen.states).toEqual(['downloading', 'installing', 'failed']);
    expect(new Set(seen.waits)).toEqual(new Set([1000]));
  });

  it('stops when the update is installed and claims nothing yet', async () => {
    const { watcher, seen, storage, step } = setup(['installing', 'installed']);
    watcher.start();
    while (await step());
    expect(seen.states).toEqual(['installing', 'installed']);
    expect(updatedTo(storage)).toBe('');
  });

  it('remembers the update only when the server says it restarts', async () => {
    const { watcher, storage, step } = setup(['installing', 'restarting', gone]);
    watcher.start();
    await step();
    expect(updatedTo(storage)).toBe('');
    await step();
    expect(updatedTo(storage)).toBe('0.2.1');
  });

  it('does not claim an update when the server stops during the download', async () => {
    const { watcher, storage, step } = setup(['downloading', gone, gone, apiError(401)]);
    watcher.start();
    while (await step());
    expect(updatedTo(storage)).toBe('');
  });

  it('stops on 401', async () => {
    const { watcher, load, step } = setup(['restarting', gone, apiError(401)]);
    watcher.start();
    while (await step());
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('keeps polling while the server is away and reports a server that stays away once', async () => {
    const { watcher, seen, step } = setup(['restarting', gone]);
    watcher.start();
    await step();
    for (let i = 0; i < 59; i++) await step();
    expect(seen.late).toEqual([]);
    await step();
    expect(seen.late).toEqual([true]);
    for (let i = 0; i < 100; i++) expect(await step()).toBe(true);
    expect(seen.late).toEqual([true]);
  });

  it('does not claim an update after the server stayed away, for example after a rollback', async () => {
    const { watcher, storage, step } = setup(['restarting', ...Array(70).fill(gone), apiError(401)]);
    watcher.start();
    await step();
    expect(updatedTo(storage)).toBe('0.2.1');
    while (await step());
    expect(updatedTo(storage)).toBe('');
  });

  it('takes the warning back when the server answers again', async () => {
    const { watcher, seen, step } = setup(['downloading', ...Array(70).fill(gone), 'downloading', 'failed']);
    watcher.start();
    while (await step());
    expect(seen.late).toEqual([true, false]);
  });

  it('is started only once and can be started again after it ended', async () => {
    const { watcher, load, step } = setup(['failed']);
    watcher.start();
    watcher.start();
    while (await step());
    expect(load).toHaveBeenCalledTimes(1);
    watcher.start();
    while (await step());
    expect(load).toHaveBeenCalledTimes(2);
  });

  it('reports nothing after stop', async () => {
    const { watcher, seen, load, step } = setup(['downloading']);
    watcher.start();
    watcher.stop();
    expect(await step()).toBe(false);
    let answer;
    load.mockImplementation(() => new Promise((r) => (answer = r)));
    watcher.start();
    const pending = step();
    watcher.stop();
    answer({ state: 'restarting', latest: 'v0.2.1' });
    await pending;
    expect(seen.states).toEqual([]);
    expect(await step()).toBe(false);
  });
});

describe('plainNotes', () => {
  it('takes out headings, bold and links', () => {
    expect(plainNotes('## Added\n\n- **Backups** of **all** apps, see [the page](https://example.com/a)\n')).toBe(
      'Added\n\n- Backups of all apps, see the page (https://example.com/a)',
    );
  });
  it('leaves other text alone', () => {
    expect(plainNotes('run `a ** b` and 2 * 3 # not a heading <b>')).toBe('run `a ** b` and 2 * 3 # not a heading <b>');
    expect(plainNotes(undefined)).toBe('');
  });
});

describe('badgeShort', () => {
  it('names the next step', () => {
    const s = { enabled: true, available: true, current: 'v1.0.0', latest: 'v1.1.0', state: 'idle' };
    expect(badgeShort(s)).toBe('Update');
    expect(badgeShort({ ...s, state: 'restarting' })).toBe('Restarting…');
    expect(badgeShort({ ...s, state: 'installed' })).toBe('Restart');
    expect(badgeShort({ ...s, available: false })).toBe('');
  });
});

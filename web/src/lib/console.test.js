import { describe, expect, it } from 'vitest';
import { HOST_CONSOLE_PATH, canConsole, chunkBytes, closeText, consoleLoginLabel, consolePath, resizeMessage, shouldAutoReconnect, vmLoginNote, wsURL } from './console.js';

describe('wsURL', () => {
  it('uses wss for https and ws for http', () => {
    expect(wsURL({ protocol: 'https:', host: 'mac.local:8443' }, '/api/x')).toBe('wss://mac.local:8443/api/x');
    expect(wsURL({ protocol: 'http:', host: 'localhost:8080' }, '/api/x')).toBe('ws://localhost:8080/api/x');
  });
});

describe('consolePath', () => {
  it('keeps the slashes of the ID', () => {
    expect(consolePath('orbstack/container/web')).toBe('/api/workloads/orbstack/container/web/console');
  });
  it('encodes unsafe characters within a segment', () => {
    expect(consolePath('orbstack/container/a b')).toBe('/api/workloads/orbstack/container/a%20b/console');
  });
});

describe('HOST_CONSOLE_PATH', () => {
  it('points to the host console endpoint', () => {
    expect(HOST_CONSOLE_PATH).toBe('/api/host/console');
  });
});

describe('resizeMessage', () => {
  it('serialises a resize message', () => {
    expect(JSON.parse(resizeMessage(120, 40))).toEqual({ type: 'resize', cols: 120, rows: 40 });
  });
});

describe('closeText', () => {
  it('prefers the server reason', () => {
    expect(closeText(4000, 'Idle timeout')).toBe('Idle timeout');
  });
  it('drops control characters from the reason', () => {
    expect(closeText(4000, 'Bad\x1b[2J\x07 reason\r\n\x9b')).toBe('Bad[2J reason');
  });
  it('falls back by code', () => {
    expect(closeText(1006, '')).toBe('connection lost');
    expect(closeText(1000, '')).toBe('connection closed');
    expect(closeText(1001, undefined)).toBe('connection closed');
  });
});

describe('canConsole', () => {
  it('allows containers, machines, and VMs', () => {
    expect(canConsole({ kind: 'container' })).toBe(true);
    expect(canConsole({ kind: 'machine' })).toBe(true);
    expect(canConsole({ kind: 'vm' })).toBe(true);
    expect(canConsole({ kind: 'other' })).toBe(false);
    expect(canConsole(undefined)).toBe(false);
  });
});

describe('shouldAutoReconnect', () => {
  it('reconnects once after Object stopped when running again', () => {
    expect(shouldAutoReconnect(4004, true, false)).toBe(true);
  });
  it('does not loop on its own attempt', () => {
    expect(shouldAutoReconnect(4004, true, true)).toBe(false);
  });
  it('stays closed while stopped or for other codes', () => {
    expect(shouldAutoReconnect(4004, false, false)).toBe(false);
    expect(shouldAutoReconnect(1000, true, false)).toBe(false);
    expect(shouldAutoReconnect(4000, true, false)).toBe(false);
    expect(shouldAutoReconnect(1006, true, false)).toBe(false);
  });
});

describe('chunkBytes', () => {
  const bytes = (n) => Uint8Array.from({ length: n }, (_, i) => i % 251);
  const join = (parts) => Uint8Array.from(parts.flatMap((p) => [...p]));

  it('returns nothing for empty input', () => {
    expect(chunkBytes(new Uint8Array(0))).toEqual([]);
  });

  it('keeps small input in one chunk', () => {
    const out = chunkBytes(bytes(10), 16);
    expect(out.length).toBe(1);
    expect(out[0].length).toBe(10);
  });

  it('splits an exact multiple into full chunks', () => {
    const out = chunkBytes(bytes(32), 16);
    expect(out.map((c) => c.length)).toEqual([16, 16]);
  });

  it('puts the remainder in the last chunk and preserves content', () => {
    const src = bytes(40);
    const out = chunkBytes(src, 16);
    expect(out.map((c) => c.length)).toEqual([16, 16, 8]);
    expect(join(out)).toEqual(src);
  });

  it('defaults to 32 KiB chunks', () => {
    const out = chunkBytes(bytes(70 * 1024));
    expect(out.map((c) => c.length)).toEqual([32768, 32768, 6144]);
  });
});

describe('consoleLoginLabel', () => {
  it('describes each case', () => {
    expect(consoleLoginLabel({ set: false })).toBe('Not set — the panel account is used');
    expect(consoleLoginLabel(null)).toBe('Not set — the panel account is used');
    expect(consoleLoginLabel({ set: true, mode: 'vm', source: 'vm' })).toBe('The same user and password as in the virtual machine');
    expect(vmLoginNote({ loginUser: 'bob', image: 'ghcr.io/cirruslabs/debian:latest' })).toBe('created');
    expect(vmLoginNote({ image: 'ghcr.io/cirruslabs/debian:latest' })).toBe('image');
    expect(vmLoginNote({ image: 'x.example/y:1' })).toBe('');
    expect(consoleLoginLabel({ set: true, user: 'bob', mode: 'linux', source: 'machine' })).toBe('bob (Linux login)');
    expect(consoleLoginLabel({ set: true, user: 'bob', mode: 'console', source: 'container' })).toBe('bob (console login)');
    expect(consoleLoginLabel({ set: true, user: 'bob', mode: 'console', source: 'compose', project: 'shop' })).toBe('bob (from Compose project shop)');
  });
});

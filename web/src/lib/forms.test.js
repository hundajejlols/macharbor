import { describe, expect, it } from 'vitest';
import { CONSOLE_USER_HINT, buildSpec, consoleLoginError, validConsoleUser, validName, validPort } from './forms.js';

describe('validName', () => {
  it('mirrors the server rule', () => {
    expect(validName('jellyfin')).toBe(true);
    expect(validName('my_app-2')).toBe(true);
    expect(validName('-x')).toBe(false);
    expect(validName('Upper')).toBe(false);
    expect(validName('')).toBe(false);
  });
});

describe('validPort', () => {
  it('accepts docker -p forms', () => {
    for (const p of ['8080:80', '80', '8080:80/udp', '127.0.0.1:8080:80']) expect(validPort(p)).toBe(true);
    for (const p of ['abc', '80:', ':80', '8080-80']) expect(validPort(p)).toBe(false);
  });
});

describe('buildSpec', () => {
  const base = { name: 'web', image: 'nginx:latest', restart: 'unless-stopped', ports: [], env: [], volumes: [] };
  it('builds a ContainerSpec, skipping empty rows', () => {
    const out = buildSpec({
      ...base,
      ports: [{ value: ' 8080:80 ' }, { value: '' }],
      env: [{ key: 'TZ', value: 'UTC' }, { key: '', value: '' }],
      volumes: [{ value: '/data:/usr/share/nginx/html' }],
    });
    expect(out.spec).toEqual({
      name: 'web',
      image: 'nginx:latest',
      ports: ['8080:80'],
      env: { TZ: 'UTC' },
      volumes: ['/data:/usr/share/nginx/html'],
      restart: 'unless-stopped',
    });
  });
  it('reports readable problems', () => {
    expect(buildSpec({ ...base, name: 'Bad Name' }).error).toMatch(/Invalid name/);
    expect(buildSpec({ ...base, image: '' }).error).toMatch(/image name/);
    expect(buildSpec({ ...base, ports: [{ value: 'x' }] }).error).toMatch(/Invalid port/);
    expect(buildSpec({ ...base, env: [{ key: '1A', value: 'v' }] }).error).toMatch(/variable name/);
    expect(buildSpec({ ...base, volumes: [{ value: '/only' }] }).error).toMatch(/Invalid volume/);
  });
});

describe('validConsoleUser', () => {
  it('mirrors the server rule', () => {
    expect(validConsoleUser('admin')).toBe(true);
    expect(validConsoleUser('_svc-1')).toBe(true);
    expect(validConsoleUser('a'.repeat(32))).toBe(true);
    expect(validConsoleUser('a'.repeat(33))).toBe(false);
    expect(validConsoleUser('root')).toBe(false);
    expect(validConsoleUser('Admin')).toBe(false);
    expect(validConsoleUser('1abc')).toBe(false);
    expect(validConsoleUser('')).toBe(false);
  });
});

describe('consoleLoginError', () => {
  const ok = { user: 'admin', password: 'longenough', repeat: 'longenough' };
  it('accepts a valid login', () => {
    expect(consoleLoginError(ok)).toBe('');
  });
  it('reports a bad user first', () => {
    expect(consoleLoginError({ ...ok, user: 'root' })).toBe(CONSOLE_USER_HINT);
  });
  it('checks the password length in bytes', () => {
    expect(consoleLoginError({ ...ok, password: 'short', repeat: 'short' })).toBe('Password must be 8 to 72 bytes.');
    expect(consoleLoginError({ ...ok, password: 'a'.repeat(73), repeat: 'a'.repeat(73) })).toBe('Password must be 8 to 72 bytes.');
    const four = 'éééé'; // 8 bytes, 4 characters
    expect(consoleLoginError({ ...ok, password: four, repeat: four })).toBe('');
    const long = 'é'.repeat(37); // 74 bytes
    expect(consoleLoginError({ ...ok, password: long, repeat: long })).toBe('Password must be 8 to 72 bytes.');
  });
  it('rejects line breaks after the length check', () => {
    const p = 'longenough\nmore';
    expect(consoleLoginError({ ...ok, password: p, repeat: p })).toBe('Password must not contain line breaks or NUL characters.');
    const q = 'long\renough';
    expect(consoleLoginError({ ...ok, password: q, repeat: q })).toBe('Password must not contain line breaks or NUL characters.');
    const n = 'long\0enough';
    expect(consoleLoginError({ ...ok, password: n, repeat: n })).toBe('Password must not contain line breaks or NUL characters.');
    expect(consoleLoginError({ ...ok, password: 'a\nb', repeat: 'a\nb' })).toBe('Password must be 8 to 72 bytes.');
  });
  it('requires matching repeat', () => {
    expect(consoleLoginError({ ...ok, repeat: 'different1' })).toBe('Passwords do not match.');
  });
});

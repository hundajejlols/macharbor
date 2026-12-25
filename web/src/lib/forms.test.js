import { describe, expect, it } from 'vitest';
import { CONSOLE_USER_HINT, checkContainer, consoleLoginError, portErrorRow, validConsoleUser, validName } from './forms.js';

describe('validName', () => {
  it('mirrors the server rule', () => {
    expect(validName('jellyfin')).toBe(true);
    expect(validName('my_app-2')).toBe(true);
    expect(validName('-x')).toBe(false);
    expect(validName('Upper')).toBe(false);
    expect(validName('')).toBe(false);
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

describe('checkContainer', () => {
  const none = { user: '', password: '', repeat: '' };
  const form = (more) => ({ image: 'example/app:1', name: 'app', restart: 'no', ports: [], folders: [], vars: [], login: none, ...more });
  const errors = (more, workloads = []) => checkContainer(form(more), workloads).errors;
  const homeflix = { kind: 'container', name: 'homeflix-web', composeProject: 'homeflix', state: 'running', ports: ['0.0.0.0:8096->8096/tcp', '[::]:8096->8096/tcp'] };

  it('builds what the server expects', () => {
    const out = checkContainer(
      form({
        image: ' example/app:1 ',
        ports: [{ mac: '8080', app: '80' }, { mac: '', app: ' ' }, { mac: '127.0.0.1:5353', app: '53/udp' }],
        folders: [{ mac: '~/media', app: '/media:ro' }, { mac: 'cache', app: '/cache' }],
        vars: [{ name: 'TZ', value: 'UTC' }, { name: '', value: '' }, { name: 'EMPTY', value: '' }],
      }),
      [homeflix],
    );
    expect(out).toEqual({
      errors: {},
      spec: { name: 'app', image: 'example/app:1', restart: 'no', ports: ['8080:80', '127.0.0.1:5353:53/udp'], volumes: ['~/media:/media:ro', 'cache:/cache'], env: { TZ: 'UTC', EMPTY: '' } },
      console: undefined,
    });
  });
  it('asks for the image and the name', () => {
    expect(errors({ image: '', name: ' ' })).toEqual({ image: 'Enter an image, for example example/recipes:latest.', name: 'Enter a name for the container.' });
    expect(Object.keys(errors({ image: 'a b', name: 'Bad Name' }))).toEqual(['image', 'name']);
    expect(errors({ image: '-v' }).image).toBeTruthy();
  });
  it('refuses the name of another container', () => {
    expect(errors({ name: 'homeflix-web' }, [homeflix]).name).toBe('There is already a container with this name.');
  });
  it('says who uses a port and offers a free one', () => {
    const busy = [homeflix, { kind: 'container', name: 'x', state: 'stopped', ports: ['8097->80/tcp'] }];
    expect(errors({ ports: [{ mac: '8096', app: '9000' }, { mac: '8098', app: '1' }] }, busy)).toEqual({ 'port-0-mac': 'homeflix already uses port 8096. Choose another one, for example 8099.' });
  });
  it('lets a new app have the port of a stopped one, or the same UDP port', () => {
    expect(errors({ ports: [{ mac: '8096', app: '80' }] }, [{ ...homeflix, state: 'stopped' }])).toEqual({});
    expect(errors({ ports: [{ mac: '8096', app: '80/udp' }] }, [homeflix])).toEqual({});
  });
  it('checks every port', () => {
    expect(errors({ ports: [{ mac: '80', app: '' }, { mac: '', app: '80' }, { mac: '0', app: '80' }, { mac: '70000', app: 'x' }, { mac: '81', app: '80/sctp' }] })).toEqual({
      'port-0-app': 'Enter a port number from 1 to 65535.',
      'port-1-mac': 'Enter a port number from 1 to 65535.',
      'port-2-mac': 'Enter a port number from 1 to 65535.',
      'port-3-mac': 'Enter a port number from 1 to 65535.',
      'port-3-app': 'Enter a port number from 1 to 65535.',
      'port-4-app': 'Enter a port number from 1 to 65535.',
    });
    expect(errors({ ports: [{ mac: '80', app: '80' }, { mac: '80', app: '81' }] })).toEqual({ 'port-1-mac': 'Port 80 is already in this form.' });
  });
  it('checks the folders', () => {
    const f = (mac, app) => Object.keys(errors({ folders: [{ mac, app }] }));
    expect(f('/a b', '/data')).toEqual([]);
    expect(f('', '/data')).toEqual(['folder-0-mac']);
    expect(f('media/films', '/data')).toEqual(['folder-0-mac']);
    expect(f('~', '/data')).toEqual(['folder-0-mac']);
    expect(f('/a:b', '/data')).toEqual(['folder-0-mac']);
    expect(f('/a', 'data')).toEqual(['folder-0-app']);
    expect(f('/a', '/b:/c')).toEqual(['folder-0-app']);
  });
  it('checks the variables', () => {
    expect(Object.keys(errors({ vars: [{ name: '', value: 'x' }, { name: '1A', value: '' }, { name: 'A', value: '1' }, { name: 'A', value: '2' }] }))).toEqual(['var-0-name', 'var-1-name', 'var-3-name']);
  });
  it('names the field of the console login that is wrong', () => {
    const login = { user: 'bob', password: 'long-enough', repeat: 'long-enough' };
    expect(errors({ login: { ...login, user: 'root' } })).toEqual({ 'c-user': CONSOLE_USER_HINT });
    expect(errors({ login: { ...login, password: '' } })).toEqual({ 'c-pass': 'Password must be 8 to 72 bytes.' });
    expect(errors({ login: { ...login, password: 'long\nenough' } })).toEqual({ 'c-pass': 'Password must not contain line breaks or NUL characters.' });
    expect(errors({ login: { ...login, repeat: '' } })).toEqual({ 'c-repeat': 'Passwords do not match.' });
  });
  it('wants a complete console login only when one is started', () => {
    const login = { user: 'bob', password: 'long-enough', repeat: 'long-enough' };
    expect(checkContainer(form({ login }), []).console).toEqual({ user: 'bob', password: 'long-enough' });
    expect(errors({ login: { ...none, repeat: 'x' } })).toEqual({ 'c-user': CONSOLE_USER_HINT });
  });
});

describe('portErrorRow', () => {
  it('finds the row with the port in a message of the server', () => {
    const rows = [{ mac: '80', app: '80' }, { mac: '127.0.0.1:8080', app: '80' }];
    expect(portErrorRow(rows, 'Something on this Mac already uses port 8080. Choose another one.')).toBe(1);
    expect(portErrorRow(rows, 'odd')).toBe(0);
  });
});

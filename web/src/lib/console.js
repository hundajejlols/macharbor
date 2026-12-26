// Pure helpers for the Console tab.

import { workloadPath } from './api.js';

// wsURL turns a Location-like {protocol, host} and a path into a WebSocket URL.
export function wsURL(loc, path) {
  return `${loc.protocol === 'https:' ? 'wss:' : 'ws:'}//${loc.host}${path}`;
}

// consolePath is the console endpoint of a workload (IDs keep their slashes).
export function consolePath(id) {
  return workloadPath(id, 'console');
}

// HOST_CONSOLE_PATH is the WebSocket endpoint for the macOS host shell.
export const HOST_CONSOLE_PATH = '/api/host/console';

// resizeMessage is the control frame telling the server the terminal size.
export function resizeMessage(cols, rows) {
  return JSON.stringify({ type: 'resize', cols, rows });
}

// closeText is the reason shown after "Session ended": the server's own
// reason when it sent one, else a generic text by close code.
// The reason is written into the terminal, so control characters (escape
// sequences, bell, newlines) are dropped.
export function closeText(code, reason) {
  const clean = (reason || '').replace(/[\u0000-\u001f\u007f-\u009f]/g, '').trim();
  if (clean) return clean;
  return code === 1006 ? 'connection lost' : 'connection closed';
}

// canConsole reports that a workload kind has a console.
export function canConsole(w) {
  return w?.kind === 'container' || w?.kind === 'machine' || w?.kind === 'vm';
}

// shouldAutoReconnect says whether a closed console should open again by
// itself: only after "Object stopped" (4004) when the object is already
// running again (a fast restart), and only once per close, never after a
// socket that was itself such an automatic attempt.
export function shouldAutoReconnect(code, active, wasAuto) {
  return code === 4004 && !!active && !wasAuto;
}

// chunkBytes splits bytes into views of at most size bytes (default 32 KiB,
// half the server's read limit), preserving order. Empty input gives [].
export function chunkBytes(bytes, size = 32 * 1024) {
  const out = [];
  for (let i = 0; i < bytes.length; i += size) out.push(bytes.subarray(i, i + size));
  return out;
}

// vmLoginNote says which login a VM came with: 'created' when the user chose it,
// 'image' for the well-known one of the ready images, or ''.
export function vmLoginNote(w) {
  if (w?.loginUser) return 'created';
  return w?.image?.startsWith('ghcr.io/cirruslabs/') ? 'image' : '';
}

// consoleLoginLabel describes the console login of an object for the summary box.
export function consoleLoginLabel(info) {
  if (!info?.set) return 'Not set — the panel account is used';
  if (info.mode === 'vm') return 'The same user and password as in the virtual machine';
  if (info.source === 'compose') return `${info.user} (from Compose project ${info.project})`;
  return `${info.user} (${info.mode === 'linux' ? 'Linux login' : 'console login'})`;
}

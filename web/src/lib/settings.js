// Logic of the page Settings.
import { accountError } from './setup.js';

export const SECTIONS = [
  { id: 'general', name: 'General', about: 'Theme, charts, start at login' },
  { id: 'account', name: 'Account', about: 'Password, devices' },
  { id: 'access', name: 'Access', about: 'Home and Tailscale, address, port' },
  { id: 'updates', name: 'Updates', about: 'Version, daily check, going back' },
  { id: 'consoles', name: 'Consoles', about: 'Idle time, saved logins' },
  { id: 'about', name: 'About and help', about: 'License, documentation, logs' },
  { id: 'remove', name: 'Start over or remove', about: 'Setup again, remove MacHarbor' },
];

// sectionOf returns the section of an address; '' is the first one.
export function sectionOf(id) {
  return id ? SECTIONS.find((s) => s.id === id) : SECTIONS[0];
}

export const LIFETIMES = [
  { value: 1, label: '1 hour' },
  { value: 12, label: '12 hours' },
  { value: 168, label: '7 days' },
];

const IDLE = [
  { value: 5, label: '5 minutes' },
  { value: 15, label: '15 minutes' },
  { value: 60, label: '1 hour' },
];

// idleOptions are the choices; a flag of the server can set another value.
export function idleOptions(minutes) {
  if (IDLE.some((o) => o.value === minutes)) return IDLE;
  return [...IDLE, { value: minutes, label: minutes < 1 ? `${Math.round(minutes * 60)} seconds` : `${minutes} minutes` }];
}

// passwordError explains what is wrong and in which field, null when nothing is.
export function passwordError({ current, password, repeat }) {
  if (!current) return { field: 'current', text: 'Type your current password.' };
  const wrong = accountError({ username: 'x', password, repeat });
  if (!wrong) return null;
  return wrong.field === 'repeat' ? { field: 'repeat', text: 'The two new passwords are not the same.' } : { field: 'password', text: wrong.text };
}

// portError explains why text is not a port for the panel, '' when it is one.
export function portError(text) {
  const ok = /^\d+$/.test(text) && Number(text) >= 1024 && Number(text) <= 65535;
  return ok ? '' : 'Use a number from 1024 to 65535.';
}

// newAddress is the panel after it has moved, for the browser at loc.
export const newAddress = (loc, port) => `https://${loc.hostname}:${port}`;

const RELEASES = 'https://github.com/hundajejlols/macharbor/releases';

// releaseURL is the page with the changes of a version.
export const releaseURL = (version) => (/^v\d+\.\d+\.\d+$/.test(version) ? `${RELEASES}/tag/${version}` : RELEASES);

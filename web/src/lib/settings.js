// Logic of the page Settings.
import { accountError } from './setup.js';

export const SECTIONS = [
  { id: 'general', name: 'General', about: 'Theme, charts, start at login' },
  { id: 'account', name: 'Account', about: 'Password, devices' },
  { id: 'consoles', name: 'Consoles', about: 'Idle time, saved logins' },
  { id: 'about', name: 'About and help', about: 'License, documentation, logs' },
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

// The choices of this browser, shared by the pages. See prefs.js.
import { RANGES } from './chart.js';
import { readPref, writePref } from './prefs.js';
import { openAtFirst } from './tasks.js';

const narrow = () => matchMedia('(max-width: 900px), (max-height: 600px)').matches;

let theme = $state(readPref('mh_theme', ['light', 'dark'], 'system'));
let range = $state(readPref('mh_range', RANGES.map((r) => r.value), 'hour'));
let tasksOpen = $state(openAtFirst(readPref('mh_tasks', ['open', 'closed'], null), narrow()));

export const prefs = {
  // system, light or dark; public/theme.js applies it.
  get theme() {
    return theme;
  },
  set theme(v) {
    theme = v;
    const stored = v === 'system' ? null : v;
    writePref('mh_theme', stored);
    dispatchEvent(new CustomEvent('mh-theme', { detail: stored }));
  },
  // The time range that the charts open with.
  get range() {
    return range;
  },
  set range(v) {
    range = v;
    writePref('mh_range', v);
  },
  get tasksOpen() {
    return tasksOpen;
  },
  set tasksOpen(v) {
    tasksOpen = v;
    writePref('mh_tasks', v ? 'open' : 'closed');
  },
};

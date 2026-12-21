// The backups and the running job, shared by the dialogs and the Backups page.
// The job is polled only while it runs; its end is reported on any page.
import { untrack } from 'svelte';
import { api } from './api.js';
import { finishedNotice } from './backups.js';
import { refresh } from './live.svelte.js';
import { notify } from './notices.svelte.js';

const POLL_MS = 1000;
const RETRY_MS = 3000;

export const backups = $state({
  list: null, // the answer of GET /api/backups
  error: '', // why it could not be read
  dialog: null, // workload whose backup dialog is open
  attended: false, // a dialog shows how the job ends
});

let timer = 0;
let seq = 0;
let watching = false;

// The daily run has short breaks between its jobs.
const busy = () => backups.list?.job?.state === 'running' || backups.list?.auto.running;

function apply(list) {
  // No job yet counts as one that ended, so that the first job is noticed too.
  const before = backups.list ? (backups.list.job ?? { seq: 0, state: 'done' }) : null;
  const notice = finishedNotice(before, list.job);
  backups.list = list;
  backups.error = '';
  if (!notice) return;
  const stays = list.job.state === 'failed' || list.job.notes.length > 0;
  if (!(backups.attended && stays)) notify(notice.text, notice.kind);
  refresh();
}

export async function loadBackups() {
  const mine = ++seq;
  clearTimeout(timer);
  let wait = POLL_MS;
  try {
    const list = await api.backups();
    if (mine !== seq) return;
    apply(list);
  } catch (e) {
    if (mine !== seq) return;
    backups.error = e.message;
    wait = RETRY_MS;
  }
  if (watching && busy()) timer = setTimeout(loadBackups, wait);
}

export const setBackupFolder = (folder) => save(api.setBackupFolder(folder));
export const setAutoBackup = (auto) => save(api.setAutoBackup(auto));

async function save(request) {
  const list = await request;
  seq++; // an answer on its way is older than this one
  apply(list);
  loadBackups();
}

export function watchBackups() {
  watching = true;
  untrack(loadBackups);
}

export function unwatchBackups() {
  watching = false;
  seq++;
  clearTimeout(timer);
  backups.list = null;
  backups.error = '';
  backups.dialog = null;
}

export function openBackup(workload) {
  backups.dialog = $state.snapshot(workload);
}

export function closeBackup() {
  backups.dialog = null;
}

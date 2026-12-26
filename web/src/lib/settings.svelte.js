// What the server says about its settings, and saving them.
import { api } from './api.js';

export function createSettings() {
  let view = $state(null); // answer of GET /api/settings
  let failed = $state('');
  let saved = $state(''); // the row that says "Saved"
  let error = $state({ key: '', text: '' }); // the row that could not be saved
  let busy = $state(false);

  async function load() {
    try {
      view = await api.settings();
      failed = '';
    } catch (e) {
      failed = e.message;
    }
  }

  // run does one change of the row key and reads the settings again. It returns
  // whether it worked.
  async function run(key, change) {
    if (busy) return false;
    busy = true;
    saved = '';
    error = { key: '', text: '' };
    try {
      await change();
      saved = key;
      return true;
    } catch (e) {
      error = { key, text: e.message };
      return false;
    } finally {
      await load(); // also after an error: the page shows what is true
      busy = false;
    }
  }

  return {
    get view() {
      return view;
    },
    get failed() {
      return failed;
    },
    get saved() {
      return saved;
    },
    get error() {
      return error;
    },
    get busy() {
      return busy;
    },
    load,
    run,
    save: (key, change) => run(key, () => api.saveSettings(change)),
    // mark says "Saved" for a choice that this browser keeps.
    mark: (key) => (saved = key),
  };
}

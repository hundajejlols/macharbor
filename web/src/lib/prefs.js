// Choices that are kept in this browser only.

// readPref returns the stored value when it is one of values, else fallback.
export function readPref(key, values, fallback, box) {
  try {
    const v = (box || localStorage).getItem(key);
    return values.includes(v) ? v : fallback;
  } catch {
    return fallback; // storage is blocked
  }
}

// writePref stores value; null forgets it.
export function writePref(key, value, box) {
  try {
    const b = box || localStorage;
    if (value === null) b.removeItem(key);
    else b.setItem(key, value);
  } catch {
    // The choice lasts until the page is loaded again.
  }
}

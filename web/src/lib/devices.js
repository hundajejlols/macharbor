// Linux devices. An object on a device has the ID "@<device>/<its ID there>",
// and a Compose project the name "@<device>/<name>", so that pages and actions
// need not care where it runs.

// What this panel can talk to, see internal/devices.
export const PROTOCOL = 1;

export const INSTALL_COMMAND = 'curl -fsSL https://github.com/hundajejlols/macharbor/releases/latest/download/macharbor-linux-install.sh | sudo sh -s -- --with-docker';

// splitRef takes "@<device>/<rest>" apart; device is '' for the Mac.
export function splitRef(ref) {
  const m = /^@([^/]+)(?:\/(.*))?$/s.exec(ref || '');
  return m ? { device: m[1], rest: m[2] || '' } : { device: '', rest: String(ref ?? '') };
}

export const inDevice = (device, rest) => (device ? `@${device}/${rest}` : rest);

// deviceView prepares a device from the server for the pages.
export function deviceView(d) {
  // Without Docker it is not known.
  const measured = !d.info?.docker?.available || d.info.memoryMeasured !== false;
  const workloads = (d.workloads || []).map((w) => ({ ...w, id: inDevice(d.id, w.id), device: d.id, memBytes: measured ? w.memBytes : null }));
  return { ...d, measured, engines: d.engines || [], workloads };
}

// deviceHost is the address without a port, as it stands in a web address.
export function deviceHost(address) {
  if (/^[^:]+:\d+$/.test(address)) return address.replace(/:\d+$/, '');
  if (/^\[.*\](:\d+)?$/.test(address)) return address.replace(/:\d+$/, '');
  return address.includes(':') ? `[${address}]` : address;
}

// routeDevice is the device that a page is about, or ''.
export function routeDevice(route) {
  if (route.name === 'device') return route.params.id;
  return ['detail', 'project'].includes(route.name) ? splitRef(route.params.id).device : '';
}

export const deviceHref = (id) => '/d/' + encodeURIComponent(id);

const clock = (d) => d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

// when is a time of today, or the day and the time.
export function when(iso, now = new Date()) {
  const d = new Date(iso);
  return d.toDateString() === now.toDateString() ? clock(d) : `${d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' })}, ${clock(d)}`;
}

// deviceTag names what is wrong with a device in a word or two, or ''.
export function deviceTag(d) {
  if (d.link === 'offline') return 'Offline';
  if (d.link === 'refused') return 'Not paired';
  return d.link === 'online' && d.engines.some((e) => !e.available) ? 'No Docker' : '';
}

// deviceGone: what is known about its apps is old, and they cannot be used.
export const deviceGone = (d) => !!d && (d.link !== 'online' || d.engines.some((e) => !e.available));

// deviceBanner explains it: { title, text, action }, or null. action is retry,
// pair or ''.
export function deviceBanner(d) {
  const { name } = d;
  if (d.link === 'offline' && d.blocked)
    return { title: `macOS does not let MacHarbor reach ${name}.`, text: 'On this Mac, turn on macharbor in System Settings, Privacy & Security, Local Network. Then try again.', action: 'retry' };
  if (d.link === 'offline') return { title: `${name} does not answer.`, text: 'Check that it has power and is on your network. Apps on it may still be running.', action: 'retry' };
  if (d.link === 'refused')
    return { title: `${name} does not accept this Mac any more.`, text: 'It was unpaired, or another device has its address now. Run sudo macharbor-agent pair on it and add it again.', action: 'pair' };
  if (d.link !== 'online') return null;
  const down = d.engines.find((e) => !e.available);
  if (down) return { title: `${down.reason || 'Docker is not running'} on ${name}.`, text: 'Its apps cannot be shown or started until this is solved on the device.', action: '' };
  if (d.info?.protocol < PROTOCOL) return { title: `The service on ${name} is older than this panel.`, text: 'Run the install command on the device again to update it. It stays connected.', action: '' };
  if (d.info?.protocol > PROTOCOL) return { title: `The service on ${name} is newer than this panel.`, text: 'Update MacHarbor on this Mac.', action: '' };
  return null;
}

// twin is another place that has an app with the same name, or ''.
export function twin(app, workloads, devices, mac) {
  const other = workloads.find((w) => (w.device || '') !== (app.device || '') && (w.composeProject || w.name) === app.name);
  return other ? (other.device ? devices.find((d) => d.id === other.device)?.name || '' : mac) : '';
}

// The left list, and how workloads are named, sorted and filtered.
import { inDevice } from './devices.js';
import { STATE_LABEL } from './format.js';
import { detailHref, projectHref } from './match.js';
import { vmOSLabel } from './vms.js';

export function compareWorkloads(a, b) {
  const av = a?.vmid > 0 ? a.vmid : 0;
  const bv = b?.vmid > 0 ? b.vmid : 0;
  if (av !== bv) {
    if (av === 0) return 1;
    if (bv === 0) return -1;
    return av - bv;
  }
  return (a?.name || '').localeCompare(b?.name || '', 'en-GB');
}

export function matchesQuery(w, query) {
  const q = (query || '').trim().toLowerCase();
  if (!q) return true;
  const vmid = w.vmid > 0 ? String(w.vmid) : '';
  return [vmid, w.name, w.image, w.composeProject, w.ip, w.os, vmOSLabel(w.os)].some((s) => s && String(s).toLowerCase().includes(q));
}

const KIND = {
  container: { icon: 'box', label: 'Docker container' },
  machine: { icon: 'monitor', label: 'Linux machine' },
  vm: { icon: 'display', label: 'Virtual machine' },
};

// listRows is the left list: every container and machine by number. A container
// of a Compose project opens the project. current is the value of aria-current.
export function listRows(workloads, route) {
  return [...(workloads || [])].sort(compareWorkloads).map((w) => {
    const kind = KIND[w.kind] || { icon: 'box', label: 'Object' };
    const state = STATE_LABEL[w.state] || STATE_LABEL.unknown;
    const project = w.kind === 'container' && w.composeProject && inDevice(w.device, w.composeProject);
    let current;
    if (route.name === 'detail' && route.params.id === w.id) current = 'page';
    else if (project && route.name === 'project' && route.params.id === project) current = 'true';
    return {
      id: w.id,
      vmid: w.vmid || 0,
      name: w.name,
      icon: kind.icon,
      about: `${kind.label}, ${state}`,
      on: w.state === 'running',
      note: w.state === 'running' ? '' : state[0].toUpperCase() + state.slice(1),
      href: project ? projectHref(project) : detailHref(w.id),
      current,
    };
  });
}

// Pure helpers and form validation for virtual machines (mirroring server rules).
import { NAME_HINT, checkConsoleLogin, validName } from './forms.js';

export const VM_CPU_MIN = 1;
export const VM_CPU_MAX = 64;
export const VM_MEMORY_GB_MIN = 1;
export const VM_MEMORY_GB_MAX = 512;
export const VM_DISK_GB_MIN = 1;
export const VM_DISK_GB_MAX = 4096;
export const CUSTOM_PRESET_ID = 'custom';
export const TART_INSTALL_CMD = 'brew install openai/tools/tart';
export const QEMU_INSTALL_CMD = 'brew install qemu';
export const VM_USER_HINT = "User must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root.";
export const UPLOAD_ACCEPT = '.iso,.qcow2,.img,.raw';

// uploadName turns the name of a local file into one that the server accepts.
export function uploadName(name) {
  const dot = name.lastIndexOf('.');
  const base = dot < 0 ? name : name.slice(0, dot);
  const ext = dot < 0 ? '' : name.slice(dot).toLowerCase();
  return base.replace(/[^a-zA-Z0-9._-]+/g, '-').replace(/^[^a-zA-Z0-9]+/, '').slice(0, 128) + ext;
}

// checkUpload returns why a file cannot be uploaded, or "".
export function checkUpload(file, files) {
  if (!/^[^.].*\.(iso|qcow2|img|raw)$/.test(uploadName(file.name))) return 'Choose an .iso, .qcow2, .img or .raw file.';
  if (!file.size) return 'This file is empty.';
  if (files.some((f) => f.name === uploadName(file.name))) return `There is already a file named ${uploadName(file.name)}.`;
  return '';
}

const BRIDGE_IF_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,31}$/;

const OS_LABELS = {
  darwin: 'macOS',
  linux: 'Linux',
};

export function vmOSLabel(os) {
  const key = (os || '').trim().toLowerCase();
  return OS_LABELS[key] || (os || '');
}

export function presetSummary(preset) {
  if (!preset) return '';
  const parts = [];
  const os = vmOSLabel(preset.os);
  if (os) parts.push(os);
  if (preset.defaultCPU > 0) parts.push(`${preset.defaultCPU} vCPU`);
  if (preset.defaultMemoryMB > 0) parts.push(`${Math.round(preset.defaultMemoryMB / 1024)} GB`);
  if (preset.defaultDiskGB > 0) parts.push(`${preset.defaultDiskGB} GB`);
  return parts.join(', ');
}

export function presetDefaults(preset) {
  if (!preset) return { cpu: 2, memoryGB: 4, diskGB: 20, source: '' };
  return {
    cpu: preset.defaultCPU || 2,
    memoryGB: preset.defaultMemoryMB ? Math.max(VM_MEMORY_GB_MIN, Math.round(preset.defaultMemoryMB / 1024)) : 4,
    diskGB: preset.defaultDiskGB || 20,
    source: preset.source || '',
  };
}

// checkVM validates the Create VM form and returns { errors, spec }.
export function checkVM(form, { engineInfo = null, workloads = [] } = {}) {
  const errors = {};
  const engine = String(form?.engine || '').trim();
  const preset = String(form?.preset || '').trim();
  const name = String(form?.name || '').trim();
  const network = String(form?.network || 'nat').trim() || 'nat';
  const bridgeIf = String(form?.bridgeIf || '').trim();
  const cpu = Number(form?.cpu);
  const memoryGB = Number(form?.memoryGB);
  const diskGB = Number(form?.diskGB);

  if (!engine) {
    errors.engine = 'Choose a VM engine.';
  } else if (engineInfo && !engineInfo.available) {
    errors.engine = engineInfo.reason || 'Selected VM engine is not available.';
  }

  // QEMU starts from an uploaded file, Tart from an OCI image.
  const uploads = engine === 'qemu';
  const iso = String(form?.iso || '');
  let source = String(form?.source || '').trim();
  let presetID = '';
  let login = null;
  if (preset && preset !== CUSTOM_PRESET_ID) {
    const found = engineInfo?.presets?.find((p) => p.id === preset);
    if (engineInfo?.presets?.length && !found) {
      errors.preset = `Unknown preset "${preset}".`;
    } else {
      presetID = preset;
      if (!source && found?.source) source = found.source;
      if (found?.needsLogin) login = { user: '', password: '', repeat: '', ...form.login };
    }
  }

  if (uploads) {
    if (!iso) errors.iso = 'Choose or upload a file.';
  } else if (!source) {
    errors.source = 'Enter an OCI image, for example ghcr.io/cirruslabs/ubuntu:latest.';
  } else if (source.startsWith('-') || /\s|\0/.test(source)) {
    errors.source = "OCI image must not contain spaces or start with '-'.";
  }

  if (!name) {
    errors.name = 'Enter a name for the virtual machine.';
  } else if (!validName(name)) {
    errors.name = NAME_HINT;
  } else if (workloads.some((w) => w.kind === 'vm' && (!engine || w.engine === engine) && w.name === name)) {
    errors.name = 'There is already a virtual machine with this name.';
  }

  // Keyed by the id of the field, as ConsoleLoginFields expects.
  const wrong = login && checkConsoleLogin(login);
  if (wrong) errors[`vml-${wrong.field}`] = wrong.field === 'user' ? VM_USER_HINT : wrong.message;

  if (!Number.isInteger(cpu) || cpu < VM_CPU_MIN || cpu > VM_CPU_MAX) {
    errors.cpu = `Enter a whole number from ${VM_CPU_MIN} to ${VM_CPU_MAX}.`;
  }

  const memoryMB = Number.isFinite(memoryGB) ? Math.round(memoryGB * 1024) : NaN;
  if (!Number.isFinite(memoryGB) || memoryGB < VM_MEMORY_GB_MIN || memoryGB > VM_MEMORY_GB_MAX) {
    errors.memoryGB = `Enter memory from ${VM_MEMORY_GB_MIN} to ${VM_MEMORY_GB_MAX} GB.`;
  }

  if (!Number.isInteger(diskGB) || diskGB < VM_DISK_GB_MIN || diskGB > VM_DISK_GB_MAX) {
    errors.diskGB = `Enter a disk size from ${VM_DISK_GB_MIN} to ${VM_DISK_GB_MAX} GB.`;
  }

  if (network !== 'nat' && network !== 'bridged') {
    errors.network = "Network must be 'nat' or 'bridged'.";
  } else if (network === 'bridged') {
    if (engineInfo && !engineInfo.supportsBridge) {
      errors.network = engineInfo.bridgeReason || 'Bridged networking is not available.';
    } else if (!bridgeIf || !BRIDGE_IF_RE.test(bridgeIf)) {
      errors.bridgeIf = 'Choose a valid host network interface.';
    } else if (engineInfo?.bridgeInterfaces?.length && !engineInfo.bridgeInterfaces.includes(bridgeIf)) {
      errors.bridgeIf = `Interface "${bridgeIf}" is not available.`;
    }
  }

  const spec = {
    engine,
    name,
    ...(uploads ? { iso } : { source }),
    ...(presetID ? { preset: presetID } : {}),
    ...(login ? { login: { user: login.user, password: login.password } } : {}),
    cpu,
    memoryMB,
    diskGB,
    network,
    ...(network === 'bridged' ? { bridgeIf } : {}),
    startAfterCreate: Boolean(form?.startAfterCreate),
    ...(form?.autoStart ? { autoStart: true } : {}),
  };

  return { errors, spec };
}

const STAGE_LABELS = {
  cloning: 'Downloading image…',
  configuring: 'Configuring hardware…',
  login: 'Starting it to set the user and password…',
  starting: 'Starting virtual machine…',
  ready: 'Ready',
};

export function vmStageLabel(stage) {
  const raw = String(stage || '').trim();
  if (!raw || raw === 'Starting') return 'Starting…';
  return STAGE_LABELS[raw.toLowerCase()] || raw;
}

// vmJobSteps builds the ordered step checklist for Variant B's progress view.
export function vmJobSteps(job, { startAfterCreate = true } = {}) {
  const rawStage = String(job?.stage || '').trim();
  const state = String(job?.state || '').trim().toLowerCase();
  const isInitial = !rawStage || rawStage === 'Starting' || (rawStage.toLowerCase() === 'starting' && job?.percent === 0);
  const stage = isInitial ? '' : rawStage.toLowerCase();
  const includeStart = startAfterCreate || stage === 'starting';
  const defs = [
    ...(job?.engine === 'qemu' ? [] : [{ id: 'cloning', label: 'Download image' }]),
    { id: 'configuring', label: 'Configure hardware' },
    ...(job?.login || stage === 'login' ? [{ id: 'login', label: 'Set user and password' }] : []),
    ...(includeStart ? [{ id: 'starting', label: 'Start virtual machine' }] : []),
  ];

  if (state === 'done' || stage === 'ready') {
    return defs.map((d) => ({ ...d, status: 'done' }));
  }

  const idx = defs.findIndex((d) => d.id === stage);
  const activeIdx = idx >= 0 ? idx : 0;
  return defs.map((d, i) => ({
    ...d,
    status: i < activeIdx ? 'done' : i === activeIdx ? 'active' : 'pending',
  }));
}

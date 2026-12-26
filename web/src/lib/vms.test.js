import { describe, expect, it } from 'vitest';
import {
  CUSTOM_PRESET_ID,
  TART_INSTALL_CMD,
  QEMU_INSTALL_CMD,
  VM_CPU_MAX,
  VM_CPU_MIN,
  VM_DISK_GB_MAX,
  VM_DISK_GB_MIN,
  VM_MEMORY_GB_MAX,
  VM_MEMORY_GB_MIN,
  checkUpload,
  VM_USER_HINT,
  checkVM,
  uploadName,
  presetDefaults,
  presetSummary,
  vmJobSteps,
  vmOSLabel,
  vmStageLabel,
} from './vms.js';

const tartInfo = {
  engine: 'tart',
  label: 'Tart',
  available: true,
  allowCustom: true,
  supportsBridge: true,
  bridgeInterfaces: ['en0', 'en1'],
  presets: [
    {
      id: 'ubuntu',
      label: 'Ubuntu',
      os: 'linux',
      source: 'ghcr.io/cirruslabs/ubuntu:latest',
      defaultCPU: 2,
      defaultMemoryMB: 4096,
      defaultDiskGB: 20,
      needsLogin: true,
    },
    {
      id: 'macos-sequoia',
      label: 'macOS Sequoia',
      os: 'darwin',
      source: 'ghcr.io/cirruslabs/macos-sequoia-base:latest',
      defaultCPU: 4,
      defaultMemoryMB: 8192,
      defaultDiskGB: 50,
    },
  ],
};

describe('vmOSLabel', () => {
  it('formats known OS codes and passes unknown values through', () => {
    expect(vmOSLabel('darwin')).toBe('macOS');
    expect(vmOSLabel('linux')).toBe('Linux');
    expect(vmOSLabel('freebsd')).toBe('freebsd');
    expect(vmOSLabel('')).toBe('');
  });
});

describe('presetSummary and presetDefaults', () => {
  it('formats Variant B preset summary lines', () => {
    expect(presetSummary(tartInfo.presets[0])).toBe('Linux, 2 vCPU, 4 GB, 20 GB');
    expect(presetSummary(tartInfo.presets[1])).toBe('macOS, 4 vCPU, 8 GB, 50 GB');
  });

  it('extracts defaults from a preset or falls back cleanly', () => {
    expect(presetDefaults(tartInfo.presets[1])).toEqual({
      cpu: 4,
      memoryGB: 8,
      diskGB: 50,
      source: 'ghcr.io/cirruslabs/macos-sequoia-base:latest',
    });
    expect(presetDefaults(null)).toEqual({ cpu: 2, memoryGB: 4, diskGB: 20, source: '' });
  });
});

describe('checkVM', () => {
  const baseForm = {
    engine: 'tart',
    preset: 'macos-sequoia',
    source: '',
    name: 'macos-lab',
    cpu: 4,
    memoryGB: 8,
    diskGB: 50,
    network: 'nat',
    bridgeIf: 'en0',
    startAfterCreate: true,
  };

  it('needs a user and a password for a preset that asks for them', () => {
    const form = { ...baseForm, preset: 'ubuntu', login: { user: 'bob', password: 'longenough', repeat: 'longenough' } };
    const check = (login) => checkVM({ ...form, login: { ...form.login, ...login } }, { engineInfo: tartInfo });
    expect(check({}).errors).toEqual({});
    expect(check({}).spec.login).toEqual({ user: 'bob', password: 'longenough' });
    expect(check({ user: 'root' }).errors).toEqual({ 'vml-user': VM_USER_HINT });
    expect(check({ password: 'short', repeat: 'short' }).errors).toEqual({ 'vml-pass': 'Password must be 8 to 72 bytes.' });
    expect(check({ repeat: 'other' }).errors).toEqual({ 'vml-repeat': 'Passwords do not match.' });
    expect(checkVM({ ...form, login: undefined }, { engineInfo: tartInfo }).errors['vml-user']).toBeTruthy();
  });

  it('sends no login when the system does not take one', () => {
    const login = { user: 'bob', password: 'longenough', repeat: 'other' };
    for (const form of [{ ...baseForm, login }, { ...baseForm, preset: CUSTOM_PRESET_ID, source: 'x.example/y:1', login }]) {
      const { errors, spec } = checkVM(form, { engineInfo: tartInfo });
      expect(errors).toEqual({});
      expect(spec).not.toHaveProperty('login');
    }
  });

  it('produces a valid VMSpec for a preset VM with NAT', () => {
    const { errors, spec } = checkVM(baseForm, { engineInfo: tartInfo, workloads: [] });
    expect(errors).toEqual({});
    expect(spec).toEqual({
      engine: 'tart',
      name: 'macos-lab',
      source: 'ghcr.io/cirruslabs/macos-sequoia-base:latest',
      preset: 'macos-sequoia',
      cpu: 4,
      memoryMB: 8192,
      diskGB: 50,
      network: 'nat',
      startAfterCreate: true,
    });
  });

  it('supports bridged networking with an available interface', () => {
    const { errors, spec } = checkVM({ ...baseForm, network: 'bridged', bridgeIf: 'en1' }, { engineInfo: tartInfo });
    expect(errors).toEqual({});
    expect(spec.network).toBe('bridged');
    expect(spec.bridgeIf).toBe('en1');
  });

  it('supports custom OCI images without sending preset', () => {
    const { errors, spec } = checkVM(
      { ...baseForm, preset: CUSTOM_PRESET_ID, source: '  ghcr.io/example/linux:1.0  ' },
      { engineInfo: tartInfo },
    );
    expect(errors).toEqual({});
    expect(spec.source).toBe('ghcr.io/example/linux:1.0');
    expect(spec.preset).toBeUndefined();
  });

  it('rejects invalid custom OCI image sources', () => {
    expect(checkVM({ ...baseForm, preset: CUSTOM_PRESET_ID, source: '' }, { engineInfo: tartInfo }).errors.source).toBeTruthy();
    expect(checkVM({ ...baseForm, preset: CUSTOM_PRESET_ID, source: '-bad' }, { engineInfo: tartInfo }).errors.source).toBeTruthy();
    expect(checkVM({ ...baseForm, preset: CUSTOM_PRESET_ID, source: 'ghcr.io/a b:1' }, { engineInfo: tartInfo }).errors.source).toBeTruthy();
  });

  it('validates VM name format and uniqueness', () => {
    expect(checkVM({ ...baseForm, name: '' }, { engineInfo: tartInfo }).errors.name).toBeTruthy();
    expect(checkVM({ ...baseForm, name: 'BadName' }, { engineInfo: tartInfo }).errors.name).toBeTruthy();
    expect(checkVM({ ...baseForm, name: '-leading' }, { engineInfo: tartInfo }).errors.name).toBeTruthy();
    const existing = [{ kind: 'vm', engine: 'tart', name: 'macos-lab' }];
    expect(checkVM(baseForm, { engineInfo: tartInfo, workloads: existing }).errors.name).toContain('already');
  });

  it('validates CPU, memory, and disk bounds', () => {
    expect(checkVM({ ...baseForm, cpu: VM_CPU_MIN - 1 }, { engineInfo: tartInfo }).errors.cpu).toBeTruthy();
    expect(checkVM({ ...baseForm, cpu: VM_CPU_MAX + 1 }, { engineInfo: tartInfo }).errors.cpu).toBeTruthy();
    expect(checkVM({ ...baseForm, cpu: 2.5 }, { engineInfo: tartInfo }).errors.cpu).toBeTruthy();
    expect(checkVM({ ...baseForm, memoryGB: 0 }, { engineInfo: tartInfo }).errors.memoryGB).toBeTruthy();
    expect(checkVM({ ...baseForm, memoryGB: 0.5 }, { engineInfo: tartInfo }).errors.memoryGB).toBeTruthy();
    expect(checkVM({ ...baseForm, memoryGB: VM_MEMORY_GB_MAX + 1 }, { engineInfo: tartInfo }).errors.memoryGB).toBeTruthy();
    expect(checkVM({ ...baseForm, diskGB: VM_DISK_GB_MIN - 1 }, { engineInfo: tartInfo }).errors.diskGB).toBeTruthy();
    expect(checkVM({ ...baseForm, diskGB: VM_DISK_GB_MAX + 1 }, { engineInfo: tartInfo }).errors.diskGB).toBeTruthy();
    expect(VM_MEMORY_GB_MIN).toBe(1);
  });

  it('validates bridged networking availability and interface', () => {
    const noBridge = { ...tartInfo, supportsBridge: false, bridgeReason: 'No active interfaces', bridgeInterfaces: [] };
    expect(checkVM({ ...baseForm, network: 'bridged', bridgeIf: 'en0' }, { engineInfo: noBridge }).errors.network).toBe('No active interfaces');
    expect(checkVM({ ...baseForm, network: 'bridged', bridgeIf: 'en9' }, { engineInfo: tartInfo }).errors.bridgeIf).toBeTruthy();
    expect(checkVM({ ...baseForm, network: 'bridged', bridgeIf: '' }, { engineInfo: tartInfo }).errors.bridgeIf).toBeTruthy();
  });

  it('reports unavailable engine', () => {
    const down = { ...tartInfo, available: false, reason: 'Tart is not installed' };
    expect(checkVM(baseForm, { engineInfo: down }).errors.engine).toBe('Tart is not installed');
    expect(TART_INSTALL_CMD).toBe('brew install openai/tools/tart');
  });
});

describe('vmJobSteps and vmStageLabel', () => {
  it('marks steps according to current stage', () => {
    expect(vmJobSteps({ state: 'running', stage: 'cloning' }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'active'],
      ['configuring', 'pending'],
      ['starting', 'pending'],
    ]);
    expect(vmJobSteps({ state: 'running', stage: 'configuring' }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'done'],
      ['configuring', 'active'],
      ['starting', 'pending'],
    ]);
    expect(vmJobSteps({ state: 'running', stage: 'starting' }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'done'],
      ['configuring', 'done'],
      ['starting', 'active'],
    ]);
    expect(vmJobSteps({ state: 'done', stage: '' }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'done'],
      ['configuring', 'done'],
      ['starting', 'done'],
    ]);
  });

  it('has a step for the login', () => {
    const ids = (job, opts) => vmJobSteps(job, opts).map((s) => [s.id, s.status]);
    expect(ids({ state: 'running', stage: 'login', login: true })).toEqual([
      ['cloning', 'done'],
      ['configuring', 'done'],
      ['login', 'active'],
      ['starting', 'pending'],
    ]);
    // After a reload the page knows only the stage.
    expect(ids({ state: 'running', stage: 'login' }, { startAfterCreate: false })).toContainEqual(['login', 'active']);
    expect(vmStageLabel('login')).toBe('Starting it to set the user and password…');
  });

  it('omits the start step when startAfterCreate is false', () => {
    expect(vmJobSteps({ state: 'running', stage: 'configuring' }, { startAfterCreate: false }).map((s) => s.id)).toEqual([
      'cloning',
      'configuring',
    ]);
  });

  it('treats the initial "Starting" job stage as step 1 without marking earlier steps done', () => {
    const initial = { state: 'running', stage: 'Starting', percent: 0 };
    expect(vmJobSteps(initial).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'active'],
      ['configuring', 'pending'],
      ['starting', 'pending'],
    ]);
    expect(vmJobSteps(initial, { startAfterCreate: false }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'active'],
      ['configuring', 'pending'],
    ]);
    expect(vmJobSteps({ state: 'running', stage: 'starting', percent: 0 }, { startAfterCreate: false }).map((s) => [s.id, s.status])).toEqual([
      ['cloning', 'active'],
      ['configuring', 'pending'],
    ]);
  });

  it('formats stage labels', () => {
    expect(vmStageLabel('Starting')).toBe('Starting…');
    expect(vmStageLabel('cloning')).toBe('Downloading image…');
    expect(vmStageLabel('configuring')).toBe('Configuring hardware…');
    expect(vmStageLabel('starting')).toBe('Starting virtual machine…');
    expect(vmStageLabel('ready')).toBe('Ready');
    expect(vmStageLabel('')).toBe('Starting…');
  });
});

describe('QEMU virtual machines', () => {
  const qemuInfo = { engine: 'qemu', label: 'QEMU', available: true, allowCustom: true, supportsBridge: false, bridgeReason: 'See the FAQ', presets: [] };
  const form = { engine: 'qemu', iso: 'debian.iso', name: 'debian-lab', cpu: 2, memoryGB: 4, diskGB: 20, network: 'nat', startAfterCreate: true, autoStart: true };

  it('sends the uploaded file instead of an OCI image', () => {
    const { errors, spec } = checkVM(form, { engineInfo: qemuInfo });
    expect(errors).toEqual({});
    expect(spec).toEqual({
      engine: 'qemu',
      name: 'debian-lab',
      iso: 'debian.iso',
      cpu: 2,
      memoryMB: 4096,
      diskGB: 20,
      network: 'nat',
      startAfterCreate: true,
      autoStart: true,
    });
  });

  it('requires a file', () => {
    expect(checkVM({ ...form, iso: '' }, { engineInfo: qemuInfo }).errors.iso).toBeTruthy();
  });

  it('has no download step', () => {
    const job = { engine: 'qemu', state: 'running', stage: 'configuring', percent: 20 };
    expect(vmJobSteps(job).map((s) => [s.id, s.status])).toEqual([
      ['configuring', 'active'],
      ['starting', 'pending'],
    ]);
    expect(vmJobSteps({ ...job, stage: 'starting', percent: 95 }).map((s) => s.status)).toEqual(['done', 'active']);
    expect(vmJobSteps({ ...job, stage: 'Starting', percent: 0 }).map((s) => s.status)).toEqual(['active', 'pending']);
  });

  it('turns file names into ones the server accepts', () => {
    expect(uploadName('Win 11 (arm).ISO')).toBe('Win-11-arm-.iso');
    expect(uploadName('.hidden.img')).toBe('hidden.img');
    expect(uploadName('debian-13_arm64.qcow2')).toBe('debian-13_arm64.qcow2');
    expect(uploadName(`${'a'.repeat(200)}.iso`)).toHaveLength(132);
  });

  it('checks a file before the upload', () => {
    const files = [{ name: 'a.iso', size: 1 }];
    expect(checkUpload({ name: 'b.iso', size: 5 }, files)).toBe('');
    expect(checkUpload({ name: 'a.iso', size: 5 }, files)).toContain('already');
    expect(checkUpload({ name: 'b.zip', size: 5 }, files)).toContain('.iso');
    expect(checkUpload({ name: 'b.iso', size: 0 }, files)).toContain('empty');
  });

  it('knows how to install QEMU', () => {
    expect(QEMU_INSTALL_CMD).toBe('brew install qemu');
  });
});

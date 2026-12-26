<script>
  import { onMount, tick } from 'svelte';
  import ConsoleLoginFields from '../components/ConsoleLoginFields.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api.js';
  import { NAME_PATTERN } from '../lib/forms.js';
  import { formatBytes } from '../lib/format.js';
  import { live, refresh } from '../lib/live.svelte.js';
  import { detailHref } from '../lib/match.js';
  import { notify } from '../lib/notices.svelte.js';
  import { link, navigate } from '../lib/router.svelte.js';
  import {
    CUSTOM_PRESET_ID,
    QEMU_INSTALL_CMD,
    TART_INSTALL_CMD,
    UPLOAD_ACCEPT,
    VM_CPU_MAX,
    VM_CPU_MIN,
    VM_DISK_GB_MAX,
    VM_DISK_GB_MIN,
    VM_MEMORY_GB_MAX,
    VM_MEMORY_GB_MIN,
    checkUpload,
    checkVM,
    presetDefaults,
    presetSummary,
    uploadName,
    vmJobSteps,
    vmStageLabel,
  } from '../lib/vms.js';

  const ENGINE_META = {
    tart: 'Apple Virtualization',
    qemu: 'ISO and disk images',
  };

  let loadState = $state('loading'); // loading | ok | error
  let loadError = $state('');
  let engines = $state([]);

  // Form fields
  let engine = $state('');
  let preset = $state('');
  let customSource = $state('');
  let name = $state('');
  let cpu = $state(2);
  let memoryGB = $state(4);
  let diskGB = $state(20);
  let network = $state('nat');
  let bridgeIf = $state('');
  let startAfterCreate = $state(true);
  let autoStart = $state(false);
  // Login of a ready-made Linux; the password is dropped once it is sent.
  let loginUser = $state('admin');
  let loginPassword = $state('');
  let loginRepeat = $state('');

  // Uploaded installer discs and disk images (QEMU)
  let files = $state([]);
  let iso = $state('');
  let upload = $state(null); // { name, share } while a file is being sent
  let uploadError = $state('');
  let confirmDelete = $state(false);
  let picker = $state();
  let uploadAbort = null;

  let fieldErrors = $state({});
  let submitError = $state('');
  let submitting = $state(false);

  // Active async creation job
  let activeJob = $state(null);
  let jobContext = $state(null);
  let cancelling = $state(false);

  let destroyed = false;
  let pollTimer = null;
  let pollSeq = 0;
  let finishedJobId = '';

  const selectedEngine = $derived(engines.find((e) => e.engine === engine) || engines[0] || null);
  const anyAvailable = $derived(engines.some((e) => e.available));
  const currentPreset = $derived(
    preset && preset !== CUSTOM_PRESET_ID ? selectedEngine?.presets?.find((p) => p.id === preset) || null : null,
  );
  const steps = $derived(
    activeJob ? vmJobSteps(activeJob, { startAfterCreate: jobContext?.startAfterCreate ?? true }) : [],
  );

  function applyEngineDefaults(info) {
    if (!info) return;
    engine = info.engine;
    const first = info.presets?.[0] || null;
    if (first) {
      preset = first.id;
      const defs = presetDefaults(first);
      cpu = defs.cpu;
      memoryGB = defs.memoryGB;
      diskGB = defs.diskGB;
    } else if (info.allowCustom) {
      preset = CUSTOM_PRESET_ID;
      ({ cpu, memoryGB, diskGB } = presetDefaults(null));
    } else {
      preset = '';
    }
    if (!info.supportsBridge && network === 'bridged') {
      network = 'nat';
    }
    bridgeIf = info.bridgeInterfaces?.[0] || '';
  }

  function selectEngine(eng) {
    const found = engines.find((e) => e.engine === eng);
    if (!found || !found.available) return;
    fieldErrors = {};
    submitError = '';
    applyEngineDefaults(found);
  }

  async function loadFiles() {
    try {
      files = await api.isos();
    } catch (e) {
      uploadError = e.message;
    }
    if (!files.some((f) => f.name === iso)) iso = files[0]?.name || '';
  }

  function selectFile(name) {
    iso = name;
    confirmDelete = false;
    uploadError = '';
    fieldErrors = { ...fieldErrors, iso: undefined };
  }

  async function uploadFile(e) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = ''; // the same file can be chosen again
    if (!file || upload) return;
    uploadError = checkUpload(file, files);
    if (uploadError) return;
    const target = uploadName(file.name);
    upload = { name: target, share: 0 };
    uploadAbort = new AbortController();
    try {
      await api.uploadISO(target, file, { signal: uploadAbort.signal, onprogress: (share) => (upload = { name: target, share }) });
      if (destroyed) return;
      await loadFiles();
      selectFile(target);
    } catch (err) {
      if (!destroyed && err.name !== 'AbortError') uploadError = err.message;
    } finally {
      upload = null;
    }
  }

  // The buttons replace each other, so the focus must move along.
  async function askDelete(ask) {
    confirmDelete = ask;
    await tick();
    document.getElementById(ask ? 'vm-file-keep' : 'vm-file-delete')?.focus();
  }

  async function deleteFile() {
    confirmDelete = false;
    uploadError = '';
    try {
      await api.deleteISO(iso);
    } catch (e) {
      uploadError = e.message;
    }
    await loadFiles();
    await tick();
    document.getElementById(iso ? 'vm-file-delete' : 'vm-upload')?.focus();
  }

  function selectPreset(id) {
    preset = id;
    if (fieldErrors.source) {
      const next = { ...fieldErrors };
      delete next.source;
      fieldErrors = next;
    }
    if (id !== CUSTOM_PRESET_ID) {
      const found = selectedEngine?.presets?.find((p) => p.id === id);
      if (found) {
        const defs = presetDefaults(found);
        cpu = defs.cpu;
        memoryGB = defs.memoryGB;
        diskGB = defs.diskGB;
      }
    }
  }

  function stopPolling() {
    pollSeq++;
    if (pollTimer !== null) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
  }

  function schedulePoll() {
    stopPolling();
    if (destroyed || !activeJob || activeJob.state !== 'running') return;
    pollTimer = setTimeout(pollJob, 1000);
  }

  async function finishJob(job) {
    if (!job || finishedJobId === job.id) return;
    finishedJobId = job.id;
    cancelling = false;
    stopPolling();
    notify(`Created virtual machine ${job.name}`, 'success');
    await refresh();
    if (destroyed) return;
    navigate(job.workloadId ? detailHref(job.workloadId) : '/', { replace: true });
  }

  async function pollJob() {
    if (destroyed || !activeJob || activeJob.state !== 'running') return;
    const seq = ++pollSeq;
    try {
      const res = await api.vmJob();
      if (destroyed || seq !== pollSeq || !activeJob) return;
      const job = res?.job;
      if (!job) {
        cancelling = false;
        activeJob = null;
        return;
      }
      activeJob = job;
      if (job.state !== 'running') {
        cancelling = false;
      }
      if (job.state === 'done') {
        await finishJob(job);
        return;
      }
      if (job.state === 'running') {
        schedulePoll();
      }
    } catch {
      if (!destroyed && seq === pollSeq && activeJob?.state === 'running') {
        schedulePoll();
      }
    }
  }

  async function loadInitial() {
    loadState = 'loading';
    loadError = '';
    try {
      const [engList, jobRes] = await Promise.all([api.vmEngines(), api.vmJob().catch(() => null)]);
      if (destroyed) return;
      engines = Array.isArray(engList) ? engList : [];
      if (engines.some((e) => e.engine === 'qemu' && e.available)) await loadFiles();
      if (destroyed) return;
      const preferred = engines.find((e) => e.available) || engines[0] || null;
      applyEngineDefaults(preferred);
      loadState = 'ok';

      if (jobRes?.job?.state === 'running') {
        cancelling = false;
        activeJob = jobRes.job;
        jobContext = null;
        schedulePoll();
      }
    } catch (e) {
      if (destroyed) return;
      loadError = e.message || 'Could not load virtual machine engines';
      loadState = 'error';
    }
  }

  onMount(() => {
    loadInitial();
    return () => {
      destroyed = true;
      uploadAbort?.abort();
      stopPolling();
    };
  });

  function focusFirstError(errors) {
    const order = [
      ['source', 'vm-source'],
      ['iso', 'vm-upload'],
      ['name', 'vm-name'],
      ['vml-user', 'vml-user'],
      ['vml-pass', 'vml-pass'],
      ['vml-repeat', 'vml-repeat'],
      ['cpu', 'vm-cpu'],
      ['memoryGB', 'vm-ram'],
      ['diskGB', 'vm-disk'],
      ['bridgeIf', 'vm-iface'],
    ];
    for (const [key, domId] of order) {
      if (errors[key]) {
        document.getElementById(domId)?.focus();
        return;
      }
    }
  }

  async function submit(e) {
    e.preventDefault();
    if (submitting || !selectedEngine?.available) return;

    const { errors, spec } = checkVM(
      {
        engine: selectedEngine.engine,
        preset,
        source: preset === CUSTOM_PRESET_ID ? customSource : '',
        name,
        cpu,
        memoryGB,
        diskGB,
        network,
        bridgeIf,
        startAfterCreate,
        iso,
        autoStart,
        login: { user: loginUser.trim(), password: loginPassword, repeat: loginRepeat },
      },
      { engineInfo: selectedEngine, workloads: live.workloads },
    );

    fieldErrors = errors;
    submitError = '';
    if (Object.keys(errors).length > 0) {
      focusFirstError(errors);
      return;
    }

    submitting = true;
    try {
      const job = await api.createVM(spec);
      if (destroyed) return;
      cancelling = false;
      loginPassword = loginRepeat = '';
      jobContext = {
        presetLabel: currentPreset ? currentPreset.label : '',
        cpu: spec.cpu,
        memoryGB: Math.round(spec.memoryMB / 1024),
        diskGB: spec.diskGB,
        startAfterCreate: spec.startAfterCreate,
      };
      activeJob = job;
      if (job.state === 'done') {
        await finishJob(job);
      } else if (job.state === 'running') {
        schedulePoll();
      }
    } catch (err) {
      if (destroyed) return;
      if (err?.status === 409) {
        try {
          const res = await api.vmJob();
          if (destroyed) return;
          if (res?.job?.state === 'running') {
            cancelling = false;
            activeJob = res.job;
            jobContext = null;
            submitError = '';
            schedulePoll();
            return;
          }
        } catch {
          if (destroyed) return;
        }
      }
      submitError = err.message || 'Could not start virtual machine creation';
    } finally {
      submitting = false;
    }
  }

  async function cancelJob() {
    if (!activeJob || activeJob.state !== 'running' || cancelling) return;
    cancelling = true;
    stopPolling();
    try {
      await api.cancelVMJob(activeJob.id);
      if (destroyed) return;
      await pollJob();
    } catch (err) {
      if (!destroyed) {
        cancelling = false;
        notify(err.message || 'Could not cancel creation', 'error');
        if (activeJob?.state === 'running') schedulePoll();
      }
    }
  }

  function backToForm() {
    stopPolling();
    cancelling = false;
    activeJob = null;
    jobContext = null;
    submitError = '';
  }

  async function copyInstallCmd(cmd) {
    try {
      await navigator.clipboard.writeText(cmd);
      notify('Command copied', 'success');
    } catch {
      notify('The browser did not allow copying', 'error');
    }
  }

  function stepTitle(step) {
    if (step.id === 'cloning') {
      return jobContext?.presetLabel ? `Download ${jobContext.presetLabel} image` : step.label;
    }
    if (step.id === 'configuring' && jobContext) {
      return `Configure ${jobContext.cpu} vCPU, ${jobContext.memoryGB} GB RAM, ${jobContext.diskGB} GB disk`;
    }
    return step.label;
  }
</script>

<main class="page">
  {#if activeJob}
    <div class="page-hd line"><h1>Creating {activeJob.name}</h1></div>
    <div class="progress-wrap">
      <div class="box">
        <div class="box-hd">
          <h2>Progress</h2>
          <span class="job-pct">{activeJob.percent ?? 0}%</span>
        </div>
        <div class="box-body">
          <div
            class="job-bar"
            role="progressbar"
            aria-label="Creation progress"
            aria-valuenow={activeJob.percent ?? 0}
            aria-valuemin="0"
            aria-valuemax="100"
          >
            <i style:width="{Math.max(0, Math.min(100, activeJob.percent ?? 0))}%"></i>
          </div>

          <ol class="steps-list">
            {#each steps as step, i (step.id)}
              <li class={step.status}>
                <span class="step-dot" aria-hidden="true">
                  {#if step.status === 'done'}<Icon name="check" size={12} />{:else}{i + 1}{/if}
                </span>
                <span class="step-body">
                  <strong>{stepTitle(step)}</strong>
                  {#if step.status === 'active' && activeJob.state === 'running'}
                    <span class="hint">{vmStageLabel(activeJob.stage)}</span>
                  {/if}
                </span>
              </li>
            {/each}
          </ol>

          {#if activeJob.state === 'running'}
            <p class="hint">You can leave this page. Creation continues in the background.</p>
          {:else if activeJob.state === 'failed'}
            <p class="alert" role="alert"><strong>Creation failed:</strong> {activeJob.error || 'Unknown error'}</p>
          {:else if activeJob.state === 'cancelled'}
            <div class="banner" role="status">
              <Icon name="alert" />
              <p>Creation of <strong>{activeJob.name}</strong> was cancelled.</p>
            </div>
          {/if}
        </div>
      </div>

      <div class="foot progress-foot">
        {#if activeJob.state === 'running'}
          <button class="btn" type="button" disabled={cancelling} onclick={cancelJob}>
            {#if cancelling}<span class="spinner" aria-hidden="true"></span>Cancelling…{:else}Cancel creation{/if}
          </button>
          <a class="btn btn-ghost" href="/" use:link>Back to overview</a>
        {:else if activeJob.state === 'done'}
          <p class="loading-msg" role="status"><span class="spinner" aria-hidden="true"></span>Opening virtual machine…</p>
        {:else}
          <button class="btn btn-primary" type="button" onclick={backToForm}>Back to form</button>
          <a class="btn" href="/" use:link>Back to overview</a>
        {/if}
      </div>
    </div>
  {:else}
    <div class="page-hd line"><h1>New virtual machine</h1></div>

    {#if loadState === 'loading'}
      <p class="loading-msg" role="status"><span class="spinner" aria-hidden="true"></span>Loading virtual machine engines…</p>
    {:else if loadState === 'error'}
      <div class="error-wrap">
        <p class="alert" role="alert"><strong>Could not load VM engines:</strong> {loadError}</p>
        <div class="foot progress-foot">
          <button class="btn" type="button" onclick={loadInitial}>Try again</button>
          <a class="btn btn-ghost" href="/" use:link>Back to overview</a>
        </div>
      </div>
    {:else if !anyAvailable}
      <div class="install-box" role="status">
        <h2>No virtual machine engine is installed on this Mac</h2>
        <p>Install one with Homebrew: Tart for ready-made macOS and Linux systems, or QEMU for your own ISO and disk images. Your existing containers and Linux machines keep working normally.</p>
        {#each [TART_INSTALL_CMD, QEMU_INSTALL_CMD] as cmd (cmd)}
          <div class="cmd-row">
            <code>{cmd}</code>
            <button class="btn sm" type="button" aria-label="Copy {cmd}" onclick={() => copyInstallCmd(cmd)}><Icon name="copy" size={14} />Copy</button>
          </div>
        {/each}
        <div><a class="btn" href="/" use:link>Back to overview</a></div>
      </div>
    {:else}
      <form class="vm-form wide" onsubmit={submit} novalidate>
        <fieldset disabled={submitting}>
          <div class="field">
            <span class="label" id="vm-engine-lbl">Engine</span>
            <div class="seg" role="radiogroup" aria-labelledby="vm-engine-lbl">
              {#each engines as eng (eng.engine)}
                <label class:disabled={!eng.available} title={!eng.available ? eng.reason : undefined}>
                  <input
                    type="radio"
                    name="vm-engine"
                    value={eng.engine}
                    checked={selectedEngine?.engine === eng.engine}
                    disabled={!eng.available}
                    onchange={() => selectEngine(eng.engine)}
                  />
                  {eng.label || eng.engine}
                  {#if ENGINE_META[eng.engine]}<span class="meta">{ENGINE_META[eng.engine]}</span>{/if}
                </label>
              {/each}
            </div>
            {#each engines.filter((e) => !e.available && e.reason) as eng (eng.engine)}<p class="hint">{eng.reason}</p>{/each}
            {#if fieldErrors.engine}<p class="err" role="alert">{fieldErrors.engine}</p>{/if}
          </div>

          {#if engine === 'qemu'}
            <div class="field">
              <span class="label" id="vm-file-lbl">System</span>
              <div class="preset-grid">
                <div class="files" role="radiogroup" aria-labelledby="vm-file-lbl">
                  {#each files as f (f.name)}
                    <label class="preset-opt">
                      <input type="radio" name="vm-file" value={f.name} checked={iso === f.name} onchange={() => selectFile(f.name)} />
                      <strong>{f.name}</strong>
                      <span>{f.name.endsWith('.iso') ? 'Installer' : 'Disk image'}, {formatBytes(f.size)}</span>
                    </label>
                {/each}
                </div>
                {#if upload}
                  <div class="preset-opt sending" role="status">
                    <strong>{upload.name}</strong>
                    <span>{upload.share < 1 ? `Uploading ${Math.floor(upload.share * 100)}%, keep this page open` : 'Saving…'}</span>
                  </div>
                {:else}
                  <button id="vm-upload" class="preset-opt" type="button" onclick={() => picker.click()}>
                    <strong>Upload a file</strong>
                    <span>ISO, QCOW2, IMG or RAW for ARM64</span>
                  </button>
                {/if}
              </div>
              <input bind:this={picker} type="file" accept={UPLOAD_ACCEPT} hidden onchange={uploadFile} />
              <div class="file-acts">
                {#if upload}
                  <button class="btn sm" type="button" onclick={() => uploadAbort?.abort()}>Cancel upload</button>
                {:else if iso && confirmDelete}
                  <span class="hint">Delete {iso} from this Mac?</span>
                  <button class="btn sm" type="button" onclick={deleteFile}>Delete</button>
                  <button class="btn sm" id="vm-file-keep" type="button" onclick={() => askDelete(false)}>Keep</button>
                {:else if iso}
                  <button class="btn sm" id="vm-file-delete" type="button" onclick={() => askDelete(true)}><Icon name="trash" size={14} />Delete selected file</button>
                {/if}
              </div>
              {#if uploadError}<p class="err" role="alert">{uploadError}</p>{/if}
              {#if fieldErrors.iso}<p class="err" role="alert">{fieldErrors.iso}</p>{/if}
            </div>
          {:else}
            <div class="field">
              <span class="label" id="vm-preset-lbl">System</span>
              <div class="preset-grid" role="radiogroup" aria-labelledby="vm-preset-lbl">
                {#each selectedEngine?.presets || [] as p (p.id)}
                  <label class="preset-opt">
                    <input
                      type="radio"
                      name="vm-preset"
                      value={p.id}
                      checked={preset === p.id}
                      onchange={() => selectPreset(p.id)}
                    />
                    <strong>{p.label}</strong>
                    <span>{presetSummary(p)}</span>
                  </label>
                {/each}
                {#if selectedEngine?.allowCustom}
                  <label class="preset-opt">
                    <input
                      type="radio"
                      name="vm-preset"
                      value={CUSTOM_PRESET_ID}
                      checked={preset === CUSTOM_PRESET_ID}
                      onchange={() => selectPreset(CUSTOM_PRESET_ID)}
                    />
                    <strong>Custom OCI image</strong>
                    <span>Enter any Tart-compatible image</span>
                  </label>
                {/if}
              </div>
              {#if fieldErrors.preset}<p class="err" role="alert">{fieldErrors.preset}</p>{/if}
            </div>

          {/if}

          {#if engine !== 'qemu' && preset === CUSTOM_PRESET_ID}
            <div class="field">
              <label for="vm-source">OCI image</label>
              <input
                id="vm-source"
                class="input mono"
                bind:value={customSource}
                placeholder="ghcr.io/cirruslabs/ubuntu:latest"
                autocomplete="off"
                autocapitalize="off"
                spellcheck="false"
                aria-invalid={!!fieldErrors.source}
              />
              {#if fieldErrors.source}<p class="err" role="alert">{fieldErrors.source}</p>{/if}
            </div>
          {/if}

          <div class="field name-field">
            <label for="vm-name">Name</label>
            <input
              id="vm-name"
              class="input"
              bind:value={name}
              required
              pattern={NAME_PATTERN}
              placeholder="ubuntu-vm"
              autocomplete="off"
              autocapitalize="off"
              spellcheck="false"
              aria-describedby="vm-name-hint"
              aria-invalid={!!fieldErrors.name}
            />
            <p id="vm-name-hint" class="hint">Lowercase letters, digits, hyphens and underscores.</p>
            {#if fieldErrors.name}<p class="err" role="alert">{fieldErrors.name}</p>{/if}
          </div>
        </fieldset>

        {#if currentPreset?.needsLogin}
          <div class="box">
            <div class="box-hd"><h2>User and password</h2></div>
            <div class="box-body">
              <ConsoleLoginFields bind:user={loginUser} bind:password={loginPassword} bind:repeat={loginRepeat} prefix="vml" disabled={submitting} errors={fieldErrors} optional guest />
              <p class="hint">You log in to the system with them. The user can run <code>sudo</code>. MacHarbor does not save the password.</p>
            </div>
          </div>
        {/if}

        <div class="box">
          <div class="box-hd">
            <h2>Hardware and network</h2>
            {#if currentPreset}<span class="hint">Pre-filled for {currentPreset.label}</span>{/if}
          </div>
          <div class="box-body">
            <fieldset disabled={submitting}>
              <div class="hw-row">
                <div class="field">
                  <label for="vm-cpu">vCPU</label>
                  <input
                    id="vm-cpu"
                    class="input num-in"
                    type="number"
                    min={VM_CPU_MIN}
                    max={VM_CPU_MAX}
                    step="1"
                    bind:value={cpu}
                    aria-invalid={!!fieldErrors.cpu}
                  />
                  {#if fieldErrors.cpu}<p class="err" role="alert">{fieldErrors.cpu}</p>{/if}
                </div>
                <div class="field">
                  <label for="vm-ram">Memory (GB)</label>
                  <input
                    id="vm-ram"
                    class="input num-in"
                    type="number"
                    min={VM_MEMORY_GB_MIN}
                    max={VM_MEMORY_GB_MAX}
                    step="1"
                    bind:value={memoryGB}
                    aria-invalid={!!fieldErrors.memoryGB}
                  />
                  {#if fieldErrors.memoryGB}<p class="err" role="alert">{fieldErrors.memoryGB}</p>{/if}
                </div>
                <div class="field">
                  <label for="vm-disk">Disk (GB)</label>
                  <input
                    id="vm-disk"
                    class="input num-in"
                    type="number"
                    min={VM_DISK_GB_MIN}
                    max={VM_DISK_GB_MAX}
                    step="1"
                    bind:value={diskGB}
                    aria-invalid={!!fieldErrors.diskGB}
                  />
                  {#if fieldErrors.diskGB}<p class="err" role="alert">{fieldErrors.diskGB}</p>{/if}
                </div>
              </div>

              <div class="field">
                <span class="label" id="vm-net-lbl">Network</span>
                <div class="net-row">
                  <div class="seg" role="radiogroup" aria-labelledby="vm-net-lbl">
                    <label>
                      <input type="radio" name="vm-net" value="nat" bind:group={network} />
                      NAT
                    </label>
                    <label
                      class:disabled={!selectedEngine?.supportsBridge}
                      title={!selectedEngine?.supportsBridge ? selectedEngine?.bridgeReason : undefined}
                    >
                      <input
                        type="radio"
                        name="vm-net"
                        value="bridged"
                        bind:group={network}
                        disabled={!selectedEngine?.supportsBridge}
                      />
                      Bridged
                    </label>
                  </div>

                  {#if network === 'bridged' && selectedEngine?.bridgeInterfaces?.length}
                    <span class="net-if">
                      <label for="vm-iface">Interface</label>
                      <select id="vm-iface" class="input" bind:value={bridgeIf} aria-invalid={!!fieldErrors.bridgeIf}>
                        {#each selectedEngine.bridgeInterfaces as iface (iface)}
                          <option value={iface}>{iface}</option>
                        {/each}
                      </select>
                    </span>
                  {/if}
                </div>
                {#if !selectedEngine?.supportsBridge && selectedEngine?.bridgeReason}
                  <p class="hint">{selectedEngine.bridgeReason}</p>
                {/if}
                {#if fieldErrors.network}<p class="err" role="alert">{fieldErrors.network}</p>{/if}
                {#if fieldErrors.bridgeIf}<p class="err" role="alert">{fieldErrors.bridgeIf}</p>{/if}
              </div>

              <label class="chk">
                <input type="checkbox" bind:checked={startAfterCreate} />
                Start after creation
              </label>
              <label class="chk">
                <input type="checkbox" bind:checked={autoStart} />
                Start with this Mac
              </label>
            </fieldset>
          </div>
        </div>

        {#if submitError}
          <p class="alert" role="alert"><strong>Could not create:</strong> {submitError}</p>
        {/if}

        <div class="foot">
          <button class="btn btn-primary" type="submit" disabled={submitting || (engine === 'qemu' && !!upload)}>
            {#if submitting}<span class="spinner" aria-hidden="true"></span>Starting…{:else}Create virtual machine{/if}
          </button>
          <a class="btn" href="/" use:link>Cancel</a>
        </div>
      </form>
    {/if}
  {/if}
</main>

<style>
  .loading-msg {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .error-wrap {
    display: grid;
    gap: 12px;
    max-width: 560px;
  }
  .vm-form {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 24px;
    max-width: 640px;
    min-width: 0;
  }
  .vm-form.wide {
    max-width: 720px;
  }
  fieldset {
    display: grid;
    gap: 16px;
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  .name-field {
    max-width: 360px;
  }
  .input.mono {
    font-family: var(--mono);
    font-size: 12px;
  }
  .input.num-in {
    font-variant-numeric: tabular-nums;
  }
  .err {
    margin: 0;
    font-size: 12px;
    color: var(--danger);
  }

  /* Segmented control */
  .seg {
    display: inline-flex;
    flex-wrap: wrap;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
    background: var(--surface-2);
    padding: 2px;
    gap: 2px;
    width: fit-content;
    max-width: 100%;
  }
  .seg label {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    padding: 0 12px;
    border-radius: 3px;
    cursor: pointer;
    color: var(--text-2);
    font-size: 13px;
    font-weight: 600;
    user-select: none;
  }
  .seg input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .seg label:has(input:checked) {
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow);
  }
  .seg label:has(input:focus-visible) {
    outline: 2px solid var(--focus);
    outline-offset: 1px;
  }
  .seg label.disabled {
    color: var(--text-3);
    cursor: not-allowed;
  }
  .seg .meta {
    font-size: 12px;
    font-weight: 400;
    color: var(--text-3);
  }

  /* Preset grid (Variant B) */
  .preset-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  .preset-opt {
    position: relative;
    display: grid;
    gap: 2px;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    cursor: pointer;
    text-align: left;
  }
  .files {
    display: contents;
  }
  button.preset-opt {
    font: inherit;
  }
  .preset-opt strong {
    overflow-wrap: anywhere;
  }
  .preset-opt.sending {
    cursor: default;
  }
  .file-acts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .preset-opt:hover {
    background: var(--surface-hover);
    border-color: var(--border-strong);
  }
  .preset-opt input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .preset-opt:has(input:checked) {
    border-color: var(--accent);
    background: var(--selected);
  }
  .preset-opt:has(input:focus-visible) {
    outline: 2px solid var(--focus);
    outline-offset: 1px;
  }
  .preset-opt strong {
    font-size: 13px;
    font-weight: 600;
    color: var(--text);
  }
  .preset-opt:has(input:checked) strong {
    color: var(--selected-text);
  }
  .preset-opt span {
    font-size: 12px;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .preset-opt:has(input:checked) span {
    color: var(--selected-text);
    opacity: 0.85;
  }

  /* Boxed hardware card (Variant B) */
  .box {
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }
  .box-hd {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 16px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
    border-radius: var(--radius) var(--radius) 0 0;
  }
  .box-hd h2 {
    margin: 0;
    font-size: 13px;
    font-weight: 600;
  }
  .box-body {
    padding: 16px;
    display: grid;
    gap: 16px;
  }

  .hw-row {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
  }
  .net-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
  }
  .net-if {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .net-if label {
    font-size: 13px;
    color: var(--text-2);
    white-space: nowrap;
  }
  .net-if select {
    width: auto;
    min-width: 140px;
  }

  .chk {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    cursor: pointer;
  }
  .chk input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }

  .foot {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
  }
  .progress-foot {
    border-top: 0;
    padding-top: 0;
  }

  /* Async progress view (Variant B) */
  .progress-wrap {
    max-width: 560px;
    display: grid;
    gap: 24px;
  }
  .job-pct {
    font-size: 13px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--text-2);
  }
  .job-bar {
    height: 6px;
    border-radius: 3px;
    background: var(--bar-track);
    overflow: hidden;
  }
  .job-bar i {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 0.25s ease;
  }
  .steps-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 12px;
  }
  .steps-list li {
    display: grid;
    grid-template-columns: 20px minmax(0, 1fr);
    gap: 12px;
    align-items: start;
  }
  .step-dot {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    font-size: 12px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    border: 1px solid var(--border-strong);
    color: var(--text-3);
    background: var(--surface);
  }
  .steps-list li.done .step-dot {
    border-color: var(--success);
    background: var(--success-soft);
    color: var(--success);
  }
  .steps-list li.active .step-dot {
    border-color: var(--accent);
    background: var(--selected);
    color: var(--selected-text);
  }
  .step-body strong {
    display: block;
    font-size: 13px;
    font-weight: 600;
  }
  .steps-list li.pending .step-body strong {
    color: var(--text-3);
    font-weight: 400;
  }

  /* Unavailable engine card */
  .install-box {
    display: grid;
    gap: 12px;
    max-width: 560px;
    padding: 16px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
  }
  .install-box h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
  }
  .install-box p {
    margin: 0;
    color: var(--text-2);
  }
  .cmd-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }
  .cmd-row code {
    flex: 1;
    min-width: 0;
    font-family: var(--mono);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .btn.sm {
    min-height: 28px;
    padding: 0 8px;
    font-size: 12px;
    gap: 4px;
  }

  @media (max-width: 720px) {
    .hw-row {
      grid-template-columns: minmax(0, 1fr);
      gap: 12px;
    }
    .preset-grid {
      grid-template-columns: minmax(0, 1fr);
    }
    .name-field {
      max-width: none;
    }
    .foot .btn {
      flex: 1;
      justify-content: center;
    }
    .btn.sm {
      min-height: 36px;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .job-bar i {
      transition: none;
    }
  }
</style>

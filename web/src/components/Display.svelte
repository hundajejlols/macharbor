<script>
  // In-browser VNC display for virtual machines (@novnc/novnc, loaded on demand).
  // Fetches a single-use ticket and VNC password from the API, connects over
  // binary WebSocket, and never logs credentials or puts them in URLs.
  import { onMount, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';

  let { id, active, hasDisplay = true, engine = '', name = '', onRestart = null } = $props();

  let frame = $state();
  let screen = $state();
  let loaded = $state(false);
  let loadFailed = $state(false);
  let status = $state('idle'); // idle | connecting | connected | disconnected | unavailable
  let reason = $state('');
  let scaleViewport = $state(true);
  let isFullscreen = $state(false);
  let restarting = $state(false);

  let RFBClass = null;
  let rfb = null;
  let destroyed = false;
  let connectSeq = 0;
  let connectedFor = '';
  let unavailableFor = '';

  onMount(() => {
    loadNoVNC();
    const onFs = () => {
      isFullscreen = Boolean(document.fullscreenElement && frame && document.fullscreenElement === frame);
    };
    document.addEventListener('fullscreenchange', onFs);
    return () => {
      destroyed = true;
      connectSeq++;
      document.removeEventListener('fullscreenchange', onFs);
      cleanupRFB();
    };
  });

  async function loadNoVNC() {
    try {
      const mod = await import('@novnc/novnc');
      if (destroyed) return;
      RFBClass = mod.default;
      loaded = true;
    } catch {
      if (destroyed) return;
      loadFailed = true;
      status = 'disconnected';
      reason = 'Could not load the display client (reload the page)';
    }
  }

  function cleanupRFB() {
    const cur = rfb;
    rfb = null;
    connectedFor = '';
    if (!cur) return;
    try {
      cur.disconnect();
    } catch {
      // already closed
    }
  }

  async function connect() {
    if (!loaded || !RFBClass || !screen || !active || !hasDisplay || destroyed || loadFailed) return;
    const seq = ++connectSeq;
    const targetId = id;
    cleanupRFB();
    status = 'connecting';
    reason = '';

    let ticket = '';
    let password = '';
    try {
      const res = await api.displayTicket(targetId);
      ticket = res?.ticket || '';
      password = res?.password || '';
    } catch (e) {
      if (destroyed || seq !== connectSeq) return;
      if (e?.status === 501) {
        unavailableFor = targetId;
        status = 'unavailable';
        reason = e.message || 'Display is not attached';
      } else {
        status = 'disconnected';
        reason = e?.message || 'Could not open display';
      }
      return;
    }

    if (destroyed || seq !== connectSeq || !active || !hasDisplay || !screen) return;

    const wsUrl = api.displayURL(targetId, ticket);
    let client;
    try {
      client = new RFBClass(screen, wsUrl, {
        credentials: { password },
        wsProtocols: ['binary'],
      });
    } catch {
      if (destroyed || seq !== connectSeq) return;
      status = 'disconnected';
      reason = 'Could not connect to display';
      return;
    }

    client.scaleViewport = scaleViewport;
    client.resizeSession = false;
    rfb = client;
    connectedFor = targetId;

    client.addEventListener('connect', () => {
      if (rfb !== client || destroyed) return;
      status = 'connected';
      reason = '';
      client.focus();
    });

    client.addEventListener('disconnect', (e) => {
      if (rfb !== client) return;
      rfb = null;
      connectedFor = '';
      if (destroyed) return;
      status = 'disconnected';
      if (!reason) {
        reason = e?.detail?.clean ? 'Display disconnected' : 'Connection lost';
      }
    });

    client.addEventListener('securityfailure', (e) => {
      if (rfb !== client || destroyed) return;
      status = 'disconnected';
      reason = e?.detail?.reason || 'Authentication failed';
    });

    client.addEventListener('credentialsrequired', () => {
      if (rfb !== client || destroyed) return;
      status = 'disconnected';
      reason = 'Display authentication failed';
      cleanupRFB();
    });
  }

  function toggleScale() {
    scaleViewport = !scaleViewport;
    if (rfb) rfb.scaleViewport = scaleViewport;
  }

  function sendCtrlAltDel() {
    if (rfb && status === 'connected') rfb.sendCtrlAltDel();
  }

  async function toggleFullscreen() {
    if (!frame) return;
    try {
      if (document.fullscreenElement === frame) {
        await document.exitFullscreen();
      } else {
        await frame.requestFullscreen();
      }
    } catch {
      // fullscreen blocked by browser policy
    }
  }

  async function handleRestart() {
    if (!onRestart || restarting) return;
    restarting = true;
    try {
      await onRestart();
      if (!destroyed && hasDisplay && status === 'unavailable') {
        unavailableFor = '';
        status = 'idle';
        reason = '';
      }
    } finally {
      restarting = false;
    }
  }

  $effect(() => {
    const canConnect = loaded && active && hasDisplay && !loadFailed;
    const currentId = id;
    const targetEl = screen;
    if (!canConnect) {
      untrack(() => {
        connectSeq++;
        unavailableFor = '';
        cleanupRFB();
        if (!active) {
          status = 'idle';
          reason = '';
        } else if (!hasDisplay) {
          status = 'unavailable';
          reason = '';
        }
      });
      return;
    }
    untrack(() => {
      if (status === 'unavailable' && unavailableFor !== currentId) {
        status = 'idle';
        reason = '';
        return;
      }
      if (targetEl && connectedFor !== currentId && unavailableFor !== currentId) {
        connect();
      }
    });
  });

  const statusText = $derived(
    status === 'connected'
      ? 'Connected'
      : status === 'disconnected'
        ? reason
          ? `Disconnected: ${reason}`
          : 'Disconnected'
        : 'Connecting…',
  );

  const showUnattached = $derived(active && (!hasDisplay || status === 'unavailable'));
</script>

{#if !active}
  <div class="disp dark-frame">
    <div class="vnc-canvas">
      <div class="vnc-msg">
        <strong>Virtual machine is stopped</strong>
        <p>Start “{name || 'this virtual machine'}” to open its display.</p>
      </div>
    </div>
  </div>
{:else if showUnattached}
  <div class="disp dark-frame">
    <div class="vnc-canvas">
      <div class="vnc-msg">
        <strong>Display is not attached</strong>
        <p>This virtual machine was started outside MacHarbor. Restart it from MacHarbor to open its screen here.</p>
        {#if onRestart}
          <button class="btn btn-primary" type="button" onclick={handleRestart} disabled={restarting}>
            {#if restarting}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="restart" size={14} />{/if}
            Restart {name || 'virtual machine'}
          </button>
        {/if}
      </div>
    </div>
  </div>
{:else}
  <div class="disp dark-frame" bind:this={frame} data-engine={engine || undefined}>
    <div class="disp-bar">
      <span class="status" role="status">
        <span class="dot" class:on={status === 'connected'} class:busy={status === 'connecting'} aria-hidden="true"></span>
        {statusText}
      </span>
      <div class="tools">
        <button class="btn sm" type="button" aria-pressed={scaleViewport} onclick={toggleScale}>
          <svg class="icon" width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9V5h4M20 9V5h-4M4 15v4h4M20 15v4h-4M9 9h6v6H9z" /></svg>
          Fit to window
        </button>
        <button class="btn sm" type="button" onclick={sendCtrlAltDel} disabled={status !== 'connected'}>
          <svg class="icon" width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6.5h18v11H3zM7 10.5h.01M10.5 10.5h.01M14 10.5h.01M17 10.5h.01M8 14h8" /></svg>
          Ctrl+Alt+Del
        </button>
        <button class="btn sm" type="button" onclick={connect} disabled={status === 'connecting' || loadFailed}>
          <Icon name="restart" size={14} />
          Reconnect
        </button>
        <button class="btn sm" type="button" aria-pressed={isFullscreen} onclick={toggleFullscreen}>
          <svg class="icon" width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" /></svg>
          {isFullscreen ? 'Exit fullscreen' : 'Fullscreen'}
        </button>
      </div>
    </div>
    <div class="vnc-canvas">
      <div class="vnc-screen" bind:this={screen}></div>
    </div>
  </div>
{/if}

<style>
  .disp {
    display: flex;
    flex-direction: column;
    flex: 1 1 0;
    min-width: 0;
    border: 1px solid #262c36;
    border-radius: var(--radius);
    overflow: hidden;
    background: #0f1115;
  }
  .disp-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    min-height: 40px;
    padding: 4px 12px;
    background: #161a20;
    border-bottom: 1px solid #262c36;
    color: #e6e9ee;
  }
  .status {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    color: #b4bbc7;
    margin-right: auto;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--state-stopped);
    flex: none;
  }
  .dot.on {
    background: var(--state-running);
  }
  .dot.busy {
    background: var(--state-warn);
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
  }
  .disp-bar .btn.sm {
    min-height: 28px;
    padding: 0 8px;
    font-size: 12px;
    gap: 4px;
    background: #1c2129;
    border-color: #363e4b;
    color: #e6e9ee;
  }
  .disp-bar .btn.sm:hover:not(:disabled) {
    background: #262c36;
    border-color: #4b5563;
  }
  .disp-bar .btn.sm[aria-pressed='true'] {
    background: #1b2843;
    border-color: #6d9bff;
    color: #a9c4ff;
  }
  .vnc-canvas {
    position: relative;
    flex: 1 1 0;
    min-height: 360px;
    aspect-ratio: 16 / 10;
    width: 100%;
    max-height: 68vh;
    background: #11161f;
    display: grid;
    place-items: center;
    overflow: hidden;
  }
  .disp:fullscreen .vnc-canvas {
    max-height: none;
    aspect-ratio: auto;
  }
  .vnc-screen {
    width: 100%;
    height: 100%;
  }
  .vnc-msg {
    padding: 32px 24px;
    text-align: center;
    color: #b4bbc7;
    max-width: 44ch;
    display: grid;
    gap: 12px;
    justify-items: center;
  }
  .vnc-msg strong {
    color: #e6e9ee;
    font-size: 15px;
  }
  .vnc-msg p {
    margin: 0;
  }
  .icon {
    flex: none;
    display: block;
  }
  @media (max-width: 720px) {
    .disp-bar {
      padding: 8px;
    }
    .status {
      width: 100%;
    }
    .disp-bar .btn.sm {
      min-height: 44px;
    }
    .vnc-canvas {
      aspect-ratio: 4 / 3;
      min-height: 240px;
    }
  }
</style>

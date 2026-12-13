<script>
  // An in-browser terminal over a WebSocket (xterm.js, loaded on demand).
  // Engine-agnostic: url is the WebSocket path, active says whether the
  // other end can be connected to. Input goes out as binary frames, size
  // changes as JSON text frames; output comes back as binary frames.
  import { onMount, untrack } from 'svelte';
  import { chunkBytes, closeText, resizeMessage, shouldAutoReconnect, wsURL } from '../lib/console.js';

  let { url, active } = $props();

  // The panel's existing narrow-screen breakpoint.
  const NARROW = '(max-width: 640px)';
  const encoder = new TextEncoder();

  let host = $state();
  let loaded = $state(false); // xterm modules are in
  let loadFailed = $state(false); // they could not be fetched
  let opened = $state(false); // the terminal has been created and shown
  let status = $state('idle'); // idle | connecting | connected | disconnected
  let reason = $state('');

  let mods = null;
  let term = null;
  let fit = null;
  let ws = null;
  let ro = null;
  let mq = null;
  let destroyed = false;

  onMount(() => {
    load();
    return () => {
      destroyed = true;
      drop(ws);
      ws = null;
      ro?.disconnect();
      mq?.removeEventListener('change', onNarrow);
      term?.dispose();
      term = null;
    };
  });

  async function load() {
    let x, f;
    try {
      [x, f] = await Promise.all([
        import('@xterm/xterm'),
        import('@xterm/addon-fit'),
        import('@xterm/xterm/css/xterm.css'),
      ]);
    } catch {
      // Typically a stale chunk name after a server upgrade: only a page
      // reload helps, so Reconnect stays disabled.
      if (destroyed) return;
      loadFailed = true;
      reason = 'Could not load the terminal (reload the page)';
      status = 'disconnected';
      return;
    }
    if (destroyed) return;
    mods = { Terminal: x.Terminal, FitAddon: f.FitAddon };
    ro = new ResizeObserver(onSize);
    ro.observe(host);
    loaded = true;
  }

  // ensureTerm creates the terminal the first time the host has a size
  // (opening xterm in a hidden element measures nothing) and says whether
  // there is one.
  function ensureTerm() {
    if (term) return true;
    if (!mods || !host || host.clientWidth === 0 || host.clientHeight === 0) return false;
    const mono = getComputedStyle(document.documentElement).getPropertyValue('--mono').trim();
    mq = matchMedia(NARROW);
    mq.addEventListener('change', onNarrow);
    term = new mods.Terminal({
      fontFamily: mono || 'monospace',
      fontSize: mq.matches ? 12 : 14,
      cursorBlink: true,
      scrollback: 5000,
      theme: { background: '#000' },
    });
    fit = new mods.FitAddon();
    term.loadAddon(fit);
    term.onData((d) => send(encoder.encode(d)));
    term.onBinary((d) => send(Uint8Array.from(d, (c) => c.charCodeAt(0) & 0xff)));
    // Fires only when cols/rows really change (after a fit).
    term.onResize(({ cols, rows }) => sendSize(cols, rows));
    term.open(host);
    fit.fit();
    opened = true;
    return true;
  }

  function onSize(entries) {
    const r = entries[entries.length - 1]?.contentRect;
    if (!r || r.width === 0 || r.height === 0) return; // hidden
    if (!term) {
      if (active && ensureTerm()) maybeConnect();
      return;
    }
    fit.fit();
  }

  function onNarrow() {
    if (!term) return;
    term.options.fontSize = mq.matches ? 12 : 14;
    if (host.clientWidth > 0) fit.fit();
  }

  function send(bytes) {
    if (ws?.readyState !== WebSocket.OPEN) return;
    for (const chunk of chunkBytes(bytes)) ws.send(chunk);
  }

  function sendSize(cols, rows) {
    if (ws?.readyState === WebSocket.OPEN) ws.send(resizeMessage(cols, rows));
  }

  // drop closes a socket without its handlers reporting anything.
  function drop(sock) {
    if (!sock) return;
    sock.onopen = sock.onmessage = sock.onclose = sock.onerror = null;
    if (sock.readyState === WebSocket.CONNECTING || sock.readyState === WebSocket.OPEN) sock.close(1000);
  }

  function maybeConnect() {
    if (!active || ws || destroyed || !ensureTerm()) return;
    connect();
  }

  function connect(auto = false) {
    if (status === 'disconnected') term.write('\r\n');
    status = 'connecting';
    reason = '';
    const sock = new WebSocket(wsURL(location, url));
    sock.binaryType = 'arraybuffer';
    ws = sock;
    sock.onopen = () => {
      if (ws !== sock) return;
      status = 'connected';
      sendSize(term.cols, term.rows);
      term.focus();
    };
    sock.onmessage = (e) => {
      if (ws !== sock) return;
      term.write(typeof e.data === 'string' ? e.data : new Uint8Array(e.data));
    };
    sock.onclose = (e) => {
      if (ws !== sock) return;
      ws = null;
      reason = closeText(e.code, e.reason);
      status = 'disconnected';
      term?.write(`\r\n\x1b[2m[Session ended: ${reason}]\x1b[0m\r\n`);
      // A fast restart can make the object running again before this close
      // arrives, so the active change found the old socket still open.
      if (!destroyed && shouldAutoReconnect(e.code, active, auto)) connect(true);
    };
  }

  // Reconnect: the old socket is closed before a new one opens, so the
  // server's console count never holds both.
  function reconnect() {
    drop(ws);
    ws = null;
    maybeConnect();
  }

  // Connect when the other end becomes available and nothing is open. When
  // it stops while connected the socket is left alone: the server closes it
  // and says why.
  $effect(() => {
    if (loaded && active) untrack(maybeConnect);
  });

  const statusText = $derived(
    status === 'connected' ? 'Connected' : status === 'disconnected' ? `Disconnected: ${reason}` : 'Connecting…',
  );
</script>

<div class="term" hidden={!active && !opened}>
  <div class="bar">
    <span class="status" class:off={status === 'disconnected'} role="status">{statusText}</span>
    <button class="btn sm" type="button" onclick={reconnect} disabled={status !== 'disconnected' || !active || loadFailed}>Reconnect</button>
  </div>
  <div class="screen" bind:this={host}></div>
</div>

<style>
  .term {
    display: flex;
    flex-direction: column;
    flex: 1 1 0;
    min-height: 240px;
    min-width: 0;
    overflow: hidden;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }
  .term[hidden] {
    display: none;
  }
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--sp-3);
    min-height: 2.15rem;
    padding: 0.3rem 10px;
    background: var(--box-head);
    border-bottom: 1px solid var(--box-head-border);
  }
  .status {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 12.5px;
    color: var(--text-2);
  }
  .status.off {
    color: var(--text);
  }
  .sm {
    min-height: 1.7rem;
    padding: 0 0.6rem;
    font-size: 12px;
  }
  .screen {
    flex: 1 1 0;
    min-height: 0;
    overflow: hidden;
    background: #000;
  }
  .screen :global(.xterm) {
    height: 100%;
    padding: 4px 6px;
  }
</style>

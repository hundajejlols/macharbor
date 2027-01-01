<script>
  // Inline stroke icons (24×24 grid), decorative: always aria-hidden.
  let { name, size = 16 } = $props();
  const paths = {
    play: 'M7 4.5v15l12-7.5z',
    stop: 'M6.5 6.5h11v11h-11z',
    restart: 'M20 11a8 8 0 1 0-2.3 5.7M20 4.5V11h-6.5',
    trash: 'M4 7h16M9 7V4.5h6V7m-8.5 0 1 12.5h9l1-12.5M10 11v5.5M14 11v5.5',
    plus: 'M12 5v14M5 12h14',
    back: 'M15 5l-7 7 7 7',
    refresh: 'M20 11a8 8 0 1 0-2.3 5.7M20 4.5V11h-6.5',
    logout: 'M14 4.5h4.5v15H14M10 8l-4 4 4 4M6 12h10',
    search: 'M10.5 17a6.5 6.5 0 1 0 0-13 6.5 6.5 0 0 0 0 13zM15.5 15.5 20 20',
    close: 'M6 6l12 12M18 6 6 18',
    box: 'M12 3 20 7.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9',
    terminal: 'M4 5h16v14H4zM7.5 9.5 10 12l-2.5 2.5M12 15h4.5',
    layers: 'M12 4 21 9l-9 5-9-5zM3 14l9 5 9-5',
    alert: 'M12 4 21.5 20h-19zM12 10v4.5M12 17.2v.3',
    external: 'M14 4.5h5.5V10M19.5 4.5 11 13M17 14v5.5H4.5V7H10',
    archive: 'M3.5 4.5h17v4.5h-17zM5 9v10.5h14V9M9.5 13h5',
    logs: 'M5 6h14M5 10h14M5 14h14M5 18h8',
    right: 'M9 5l7 7-7 7',
    up: 'M5 15l7-7 7 7',
    down: 'M5 9l7 7 7-7',
    menu: 'M4 7h16M4 12h16M4 17h16',
    copy: 'M9 9h10.5v10.5H9zM5.5 15H4.5V4.5H15v1',
    user: 'M12 12a3.8 3.8 0 1 0 0-7.6 3.8 3.8 0 0 0 0 7.6zM4.5 20c.8-3.6 3.8-5 7.5-5s6.7 1.4 7.5 5',
    more: 'M5.5 12h.01M12 12h.01M18.5 12h.01',
    monitor: 'M3 4.5h18v12H3zM8 20.5h8M12 16.5v4',
    display: 'M3 4.5h18v12H3zM8 20.5h8M12 16.5v4M6.5 8h4v3h-4z',
    server: 'M4 4.5h16v6H4zM4 13.5h16v6H4zM7.5 7.5h.01M7.5 16.5h.01',
    board: 'M6 6h12v12H6zM10 10h4v4h-4zM9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3',
    lock: 'M7 11V8a5 5 0 0 1 10 0v3M5 11h14v9H5z',
    clock: 'M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM12 8v4l3 2',
    download: 'M12 4v11M7.5 11 12 15.5 16.5 11M5 20h14',
    shield: 'M12 3 5 6v5c0 5 3 8 7 10 4-2 7-5 7-10V6z',
    blocked: 'M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM6.5 6.5l11 11',
    minus: 'M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM8 12h8',
    gear: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM19.4 13.5l1.6 1.2-2 3.5-1.9-.8a7.6 7.6 0 0 1-2.6 1.5L14.2 21h-4l-.3-2.1a7.6 7.6 0 0 1-2.6-1.5l-1.9.8-2-3.5 1.6-1.2a7.5 7.5 0 0 1 0-3L3.4 9.3l2-3.5 1.9.8a7.6 7.6 0 0 1 2.6-1.5L10.2 3h4l.3 2.1a7.6 7.6 0 0 1 2.6 1.5l1.9-.8 2 3.5-1.6 1.2a7.5 7.5 0 0 1 0 3z',
    check: 'M5 12.5l4.5 4.5L19 7.5',
  };
  const filled = new Set(['play', 'stop']);
</script>

<svg
  class="icon"
  width={size}
  height={size}
  viewBox="0 0 24 24"
  aria-hidden="true"
  focusable="false"
  fill={filled.has(name) ? 'currentColor' : 'none'}
  stroke="currentColor"
  stroke-width={filled.has(name) ? 1.2 : name === 'more' ? 3 : 1.8}
  stroke-linecap="round"
  stroke-linejoin="round"><path d={paths[name]} /></svg>

<style>
  .icon {
    flex: none;
    display: block;
  }
</style>

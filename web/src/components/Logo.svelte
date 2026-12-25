<script>
  // The "Sail" mark. Always next to the name, so it is hidden from screen readers.
  let { size = 24 } = $props();
</script>

<svg width={size} height={size} viewBox="0 0 16 16" aria-hidden="true" focusable="false">
  <rect width="16" height="16" rx="3.5" fill="#14224F" />
  <path fill="#F28A24" d="M6.11 1.79L10.31 6L6.11 10.21L4.69 8.79L7.49 6L4.69 3.21Z" />
  <path fill="#FFFFFF" d="M2 11H14L12 13H4L2 12Z" />
</svg>

<style>
  svg {
    display: block;
    flex: none;
  }
</style>

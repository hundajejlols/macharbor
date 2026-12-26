<script>
  // Work without a known end: a rolling sea, never a filling bar.
  const id = $props.id();
</script>

<svg width="100%" height="12" aria-hidden="true">
  <defs>
    <pattern id="waves-{id}" width="32" height="12" patternUnits="userSpaceOnUse">
      <path d="M0 6Q8 0 16 6T32 6" fill="none" stroke="currentColor" stroke-width="2" />
    </pattern>
  </defs>
  <rect x="-32" width="200%" height="12" fill="url(#waves-{id})" />
</svg>

<style>
  svg {
    display: block;
    overflow: hidden;
    color: var(--accent);
  }
  rect {
    animation: roll 1.4s linear infinite;
  }
  @keyframes roll {
    to {
      transform: translateX(32px);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    rect {
      animation: none;
    }
  }
</style>

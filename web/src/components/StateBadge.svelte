<script>
  import { STATE_LABEL } from '../lib/format.js';
  // compact: dot only visually, text kept for screen readers.
  let { state, compact = false } = $props();
  const label = $derived(STATE_LABEL[state] || STATE_LABEL.unknown);
</script>

<span class="state state-{state}" class:compact title={compact ? label : undefined}>
  <span class="dot" aria-hidden="true"></span>
  <span class={compact ? 'sr-only' : 'text'}>{label}</span>
</span>

<style>
  .state {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    white-space: nowrap;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .dot {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--state-color, var(--state-unknown));
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--state-color, var(--state-unknown)) 18%, transparent);
  }
  .state-running {
    --state-color: var(--state-running);
  }
  .state-stopped {
    --state-color: var(--state-stopped);
  }
  .state-starting,
  .state-paused {
    --state-color: var(--state-warn);
  }
  .state-starting .dot {
    animation: pulse 1.2s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.35;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .state-starting .dot {
      animation: none;
    }
  }
</style>

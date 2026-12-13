import { describe, expect, it } from 'vitest';
import { shouldDismiss } from './dismiss.js';

// Minimal element stand-in: contains() checks a parent chain.
const el = (parent = null) => ({ parent, contains(t) {
  for (let n = t; n; n = n.parent) if (n === this) return true;
  return false;
} });

describe('shouldDismiss', () => {
  const menu = el();
  const item = el(menu);
  const toggle = el();
  const elsewhere = el();

  it('closes on Escape only', () => {
    expect(shouldDismiss({ type: 'keydown', key: 'Escape' }, menu)).toBe(true);
    expect(shouldDismiss({ type: 'keydown', key: 'Enter' }, menu)).toBe(false);
  });

  it('closes on a press outside, not inside', () => {
    expect(shouldDismiss({ type: 'pointerdown', target: elsewhere }, menu)).toBe(true);
    expect(shouldDismiss({ type: 'pointerdown', target: item }, menu)).toBe(false);
    expect(shouldDismiss({ type: 'pointerdown', target: menu }, menu)).toBe(false);
  });

  it('does not treat ignored elements (the toggle) as outside', () => {
    expect(shouldDismiss({ type: 'pointerdown', target: toggle }, menu, [toggle])).toBe(false);
    expect(shouldDismiss({ type: 'pointerdown', target: toggle }, menu, [null])).toBe(true);
  });

  it('ignores other events', () => {
    expect(shouldDismiss({ type: 'click', target: elsewhere }, menu)).toBe(false);
  });
});

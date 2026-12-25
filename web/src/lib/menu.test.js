import { describe, expect, it } from 'vitest';
import { menuShift } from './menu.js';

describe('menuShift', () => {
  it('leaves a menu alone that fits', () => {
    expect(menuShift({ left: 122, right: 322 }, 390)).toBe(0);
  });
  it('moves a menu right that starts left of the screen', () => {
    expect(menuShift({ left: -57, right: 143 }, 390)).toBe(65);
  });
  it('moves a menu left that ends right of the screen', () => {
    expect(menuShift({ left: 200, right: 400 }, 390)).toBe(-18);
  });
  it('shows the start of a menu that is wider than the screen', () => {
    expect(menuShift({ left: -50, right: 400 }, 390)).toBe(58);
  });
});

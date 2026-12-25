const EDGE = 8; // free space between a menu and the edge of the window, in px

// menuShift is how far to move a menu to the right, so that it stays inside a
// window of the given width. Negative is to the left.
export function menuShift({ left, right }, width) {
  if (left < EDGE) return EDGE - left;
  if (right > width - EDGE) return Math.max(width - EDGE - right, EDGE - left);
  return 0;
}

// insideWindow is an action for an open menu that is placed by its right edge.
export function insideWindow(node) {
  const shift = menuShift(node.getBoundingClientRect(), document.documentElement.clientWidth);
  if (shift) node.style.right = `${-shift}px`;
}

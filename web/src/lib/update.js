// Helpers for the "new version available" badge in the top bar.

const RELEASE_PAGE_PREFIX = 'https://github.com/hundajejlols/macharbor/releases/';

// The top bar re-reads /api/update this often; the server answers from memory.
export const REFRESH_MS = 60 * 60 * 1000;

// badgeText returns "⬆ 0.1.5 available" when a newer release exists, else "".
export function badgeText(status) {
  if (!status?.enabled || !status.available || !status.latest) return '';
  return `⬆ ${String(status.latest).replace(/^v/, '')} available`;
}

// safeReleaseURL returns url only when it is a MacHarbor release page.
export function safeReleaseURL(url) {
  return typeof url === 'string' && url.startsWith(RELEASE_PAGE_PREFIX) ? url : '';
}

// Deliberate logout: live data is stopped before the session is ended on the
// server, and any 401 seen meanwhile (from the logout call itself or from
// requests still in flight) is not treated as an expired session.

export function createLogout({ stopLive, apiLogout }) {
  let loggingOut = false;
  return {
    get loggingOut() {
      return loggingOut;
    },
    // isSessionExpiry tells whether an "unauthorized" event in the given
    // App phase means the session expired (and "Session expired" should show).
    isSessionExpiry(phase) {
      return phase === 'app' && !loggingOut;
    },
    async logout() {
      loggingOut = true;
      try {
        stopLive();
        await apiLogout();
      } catch {
        // the session may already be gone
      } finally {
        loggingOut = false;
      }
    },
  };
}

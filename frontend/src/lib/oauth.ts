// Sign-in with GitHub or Microsoft leaves this page and comes back with tokens in the address.
// They count only when this browser asked for them: a link made by somebody else would otherwise
// sign the visitor into that person's account. The mark is not bound to the tab, because a phone may
// come back in a new one, and lives as long as the state cookie of the Worker.

const KEY = 'cloudhive_oauth_started'
const LIFE_MS = 10 * 60 * 1000

export function startOAuth(provider: 'google' | 'github' | 'microsoft'): void {
  localStorage.setItem(KEY, String(Date.now()))
  window.location.href = `/api/v1/auth/oauth/${provider}`
}

/** True once after startOAuth. */
export function finishOAuth(): boolean {
  const started = Number(localStorage.getItem(KEY))
  localStorage.removeItem(KEY)
  return Date.now() - started < LIFE_MS
}

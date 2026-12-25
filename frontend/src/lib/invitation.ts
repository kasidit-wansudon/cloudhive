// The secret token of an invitation link. It is in the fragment of the address, which browsers never
// send to a server, and waits in this tab while its owner signs in or creates an account.

const KEY = 'cloudhive_invitation'

export const invitationURL = (token: string): string => `${window.location.origin}/invite#${token}`

export const pendingInvitation = (): string => sessionStorage.getItem(KEY) ?? ''
export const keepInvitation = (token: string): void => sessionStorage.setItem(KEY, token)
export const forgetInvitation = (): void => sessionStorage.removeItem(KEY)

/** Where to go after signing in: back to an open invitation, to the page asked for, or to the dashboard. */
export const afterSignIn = (redirect?: unknown): string =>
  pendingInvitation() ? '/invite' : (typeof redirect === 'string' && redirect) || '/dashboard'

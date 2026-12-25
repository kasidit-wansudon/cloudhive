/**
 * May a social sign-in open an existing account with the same address?
 * Both sides must have proven the address. Otherwise somebody could register another person's
 * address with a password first and keep access after the owner signs in with Google.
 * An invited account has no password yet, so the provider's proof is enough.
 */
export function mayLink(account: { status: string; email_verified: number }, providerVerified: boolean): boolean {
  return providerVerified && (account.status === 'invited' || account.email_verified === 1)
}

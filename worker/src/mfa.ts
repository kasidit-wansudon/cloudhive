// The second factor: a code from the authenticator app or one of the recovery codes. Each works once.

import { fail, sha256, totpStep } from './lib'
import { type Ctx, db } from './core'
import { clearAttempts, takeAttempt } from './attempts'

export interface MfaRow {
  secret: string
  backup_codes: string
}

export const enabledMfa = (c: Ctx, userId: string): Promise<MfaRow | null> =>
  db(c).prepare('SELECT secret, backup_codes FROM mfa_secrets WHERE user_id = ? AND verified = 1').bind(userId).first<MfaRow>()

/** Uses the code up, or answers MFA_INVALID with the given status. */
export async function useSecondFactor(c: Ctx, userId: string, mfa: MfaRow, code: string, status: number): Promise<void> {
  const key = `mfa:${userId}`
  await takeAttempt(c, key)
  if (!(await useAppCode(c, userId, mfa.secret, code)) && !(await useBackupCode(c, userId, mfa.backup_codes, code))) {
    fail(status, 'MFA_INVALID', 'this code is wrong or was already used')
  }
  await clearAttempts(c, key)
}

async function useAppCode(c: Ctx, userId: string, secret: string, code: string): Promise<boolean> {
  const step = await totpStep(secret, code)
  if (step === null) return false
  const r = await db(c).prepare('UPDATE mfa_secrets SET last_step = ?1 WHERE user_id = ?2 AND last_step < ?1').bind(step, userId).run()
  return r.meta.changes === 1
}

async function useBackupCode(c: Ctx, userId: string, stored: string, code: string): Promise<boolean> {
  const list: string[] = JSON.parse(stored || '[]')
  const i = list.indexOf(await sha256(code.toUpperCase()))
  if (i < 0) return false
  list.splice(i, 1)
  // Guard against two logins racing on the same code.
  const r = await db(c)
    .prepare('UPDATE mfa_secrets SET backup_codes = ? WHERE user_id = ? AND backup_codes = ?')
    .bind(JSON.stringify(list), userId, stored)
    .run()
  return r.meta.changes === 1
}

// Limits wrong guesses of passwords and two-factor codes.

import { clientIP, fail, now, sha256 } from './lib'
import { type Ctx, db } from './core'
import { network } from './network'

const MAX = 10
const WINDOW_MS = 15 * 60 * 1000

/** Per address and network, so that a stranger cannot lock somebody else out. */
export const loginKey = async (c: Ctx, email: string): Promise<string> =>
  `login:${await sha256(`${network(clientIP(c.req) ?? '')}|${email}`)}`

/** Counts an attempt before it is checked, so that many at once do not slip through; answers 429 after too many. */
export async function takeAttempt(c: Ctx, key: string): Promise<void> {
  const [, counted] = await db(c).batch([
    db(c).prepare('DELETE FROM attempts WHERE expires_at <= ?').bind(now()),
    db(c)
      .prepare(
        `INSERT INTO attempts (key, count, expires_at) VALUES (?1, 1, ?2)
         ON CONFLICT (key) DO UPDATE SET count = count + 1 WHERE count < ?3 RETURNING count`,
      )
      .bind(key, new Date(Date.now() + WINDOW_MS).toISOString(), MAX),
  ])
  if (!counted.results.length) fail(429, 'TOO_MANY_ATTEMPTS', 'Too many wrong attempts. Please try again in 15 minutes.')
}

/** After a right answer the count starts again. */
export async function clearAttempts(c: Ctx, key: string): Promise<void> {
  await db(c).prepare('DELETE FROM attempts WHERE key = ?').bind(key).run()
}

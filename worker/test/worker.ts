// Entry of the test Worker: the real one, with a stand-in for GitHub's sign-in.
// The authorization code is the address of the person who signs in. Google's keys are the key of the
// test (TEST_GOOGLE_KEY). With the header X-Test-Slow the database takes time, as the real one does;
// the local one answers too fast to show what happens when two requests meet.

import worker from '../src/index'
import type { Env } from '../src/lib'

let googleKey = ''
const realFetch = globalThis.fetch
globalThis.fetch = async (input, init) => {
  const url = String(input instanceof Request ? input.url : input)
  const email = new Headers(init?.headers).get('Authorization')?.slice('Bearer '.length) ?? ''
  if (url === 'https://github.com/login/oauth/access_token') {
    return Response.json({ access_token: (init!.body as URLSearchParams).get('code') })
  }
  if (url === 'https://api.github.com/user') return Response.json({ id: email, login: 'test', name: 'Test User' })
  if (url === 'https://api.github.com/user/emails') return Response.json([{ email, primary: true, verified: true }])
  if (url.startsWith('https://www.googleapis.com/service_accounts/')) {
    return new Response(`{"keys":[${atob(googleKey)}]}`, { headers: { 'Content-Type': 'application/json' } })
  }
  return realFetch(input, init)
}

const real = Symbol('statement')
const pause = () => new Promise((r) => setTimeout(r, 5 + Math.random() * 10))
const slowly = async <T>(work: () => Promise<T>): Promise<T> => {
  await pause()
  const result = await work()
  await pause()
  return result
}

const slowStatement = (s: D1PreparedStatement): any => ({
  [real]: s,
  bind: (...v: unknown[]) => slowStatement(s.bind(...v)),
  first: () => slowly(() => s.first()),
  run: () => slowly(() => s.run()),
  all: () => slowly(() => s.all()),
})
const slowDB = (db: D1Database): any => ({
  prepare: (query: string) => slowStatement(db.prepare(query)),
  batch: (list: any[]) => slowly(() => db.batch(list.map((s) => s[real]))),
})

export default {
  fetch(req: Request, env: Env & { TEST_GOOGLE_KEY?: string }) {
    googleKey = env.TEST_GOOGLE_KEY ?? ''
    return worker.fetch(req, req.headers.has('X-Test-Slow') ? { ...env, DB: slowDB(env.DB) } : env)
  },
}

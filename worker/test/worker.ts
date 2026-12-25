// Entry of the test Worker: the real one, with a stand-in for GitHub's sign-in.
// The authorization code is the address of the person who signs in.

import worker from '../src/index'

const realFetch = globalThis.fetch
globalThis.fetch = async (input, init) => {
  const url = String(input instanceof Request ? input.url : input)
  const email = new Headers(init?.headers).get('Authorization')?.slice('Bearer '.length) ?? ''
  if (url === 'https://github.com/login/oauth/access_token') {
    return Response.json({ access_token: (init!.body as URLSearchParams).get('code') })
  }
  if (url === 'https://api.github.com/user') return Response.json({ id: email, login: 'test', name: 'Test User' })
  if (url === 'https://api.github.com/user/emails') return Response.json([{ email, primary: true, verified: true }])
  return realFetch(input, init)
}

export default worker

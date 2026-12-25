const MAX = 50 // the API takes 3 to 50 characters: a-z, digits and dashes
const madeUp = `org-${crypto.getRandomValues(new Uint32Array(1))[0].toString(16).padStart(8, '0')}`

/** The workspace ID for a name. A name without three usable letters, for example a Thai one, gets a made-up ID. */
export function slugify(name: string): string {
  const slug = name
    .toLowerCase()
    .replace(/[^a-z0-9\s_-]/g, '')
    .replace(/[\s_-]+/g, '-')
    .replace(/^-/, '')
    .slice(0, MAX)
    .replace(/-$/, '')
  return slug.length >= 3 ? slug : madeUp
}

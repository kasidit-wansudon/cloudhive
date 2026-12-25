/** The same day n months later, or the last day of a shorter month. */
export function addMonths(from: Date, n: number): Date {
  const d = new Date(from)
  d.setUTCDate(1)
  d.setUTCMonth(d.getUTCMonth() + n)
  const last = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0)).getUTCDate()
  d.setUTCDate(Math.min(from.getUTCDate(), last))
  return d
}

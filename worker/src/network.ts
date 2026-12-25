/** An IPv6 customer has a whole /64, so its first four groups count as one address. */
export function network(ip: string): string {
  if (!ip.includes(':')) return ip
  return [...ip.split('::')[0].split(':'), '0', '0', '0', '0'].slice(0, 4).join(':')
}

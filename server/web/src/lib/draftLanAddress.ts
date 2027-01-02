// Only persist complete HTTP origins. Credentials, paths, query strings and
// fragments can carry secrets and must never enter a browser draft.
export function draftLanAddress(
  value: string,
  mode: 'stock' | 'standalone' = 'standalone'
): string {
  const address = value.trim()
  const match = /^(https?):\/\/([A-Za-z\d.-]+|\[[A-Fa-f\d:.]+\])(?::([1-9]\d{0,4}))?\/?$/.exec(
    address
  )
  if (!match) return ''
  const [, scheme, host, port] = match
  let parsed: URL
  try {
    parsed = new URL(address)
  } catch {
    return ''
  }
  if (mode === 'standalone') {
    // Allow literal IPv6, DNS and canonical IPv4. The URL parser normalizes
    // ambiguous numeric aliases such as 0x7f000001 to a different hostname.
    return host.startsWith('[') || parsed.hostname === host.toLowerCase() ? address : ''
  }
  // The stock Program Maker accepts only canonical private IPv4 over HTTP/80.
  if (scheme !== 'http' || (port && port !== '80') || parsed.hostname !== host) return ''
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(host)) return ''
  const [a, b] = host.split('.').map(Number)
  return a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) ? address : ''
}

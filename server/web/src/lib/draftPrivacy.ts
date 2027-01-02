// Authoring fields can contain pasted JSON, XML, URLs or shell snippets.
// Check structured field names as well as the text owners paste into them.
const credentialKey =
  /^(?:api[_ -]?key|(?:access|refresh|csrf|session|auth|id)[_ -]?token|password|passwd|passphrase|client[_ -]?secret|private[_ -]?key|authorization|proxy[_ -]?authorization|secret[_ -]?(?:key|access[_ -]?key)|cookie|set-cookie)$/i

const credentialText = [
  /\b(?:bearer|authorization\s*:\s*basic)\s+[\w+/=.-]+/i,
  /(?:\b(?:sk-(?:ant-)?|AIza|gh[opusr]_|github_pat_|xox[baprs]-)[\w-]{6,}|-----BEGIN [A-Z ]*PRIVATE KEY-----)/,
  /\b[a-z][a-z\d+.-]{0,20}:\/\/[^\s/:@]+:[^\s/@]+@/i,
  /\b(?:api[_ -]?key|(?:access|refresh|csrf|session|auth|id)[_ -]?token|password|passwd|passphrase|client[_ -]?secret|private[_ -]?key|secret[_ -]?(?:key|access[_ -]?key)|authorization|(?:set-)?cookie)["']?\s*[:=]\s*["']?[^\s"',}\]]/i,
  /<\s*(?:api[_-]?key|(?:access|refresh|csrf|session|auth|id)[_-]?token|password|passwd|passphrase|client[_-]?secret|private[_-]?key|authorization)\b[^>]*>\s*[^<\s]/i,
]

function containsCredentialText(text: string): boolean {
  if (credentialText.some((pattern) => pattern.test(text))) return true
  if (!text.includes('%') && !text.includes('+')) return false
  // Check each ASCII escape independently so an incomplete escape elsewhere
  // in a form does not hide a credential in a query parameter.
  const decoded = text.replace(/\+|%([0-7][0-9a-f])/gi, (_, byte) =>
    byte ? String.fromCharCode(parseInt(byte, 16)) : ' '
  )
  return decoded !== text && credentialText.some((pattern) => pattern.test(decoded))
}

export function containsCredentialMaterial(value: unknown): boolean {
  const pending = [value]
  const seen = new Set<object>()
  while (pending.length) {
    const item = pending.pop()
    if (typeof item === 'string') {
      if (containsCredentialText(item)) return true
    } else if (item && typeof item === 'object' && !seen.has(item)) {
      seen.add(item)
      for (const [key, field] of Object.entries(item)) {
        if (credentialKey.test(key) && field != null && field !== '') return true
        pending.push(field)
      }
    }
  }
  return false
}

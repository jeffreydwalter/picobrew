import type { AISettings } from '../types'

export function isAIEnabled(settings: AISettings | null | undefined): boolean {
  const authMode = settings?.auth_mode || 'api_key'
  return Boolean(
    settings?.enabled &&
    settings.model?.trim() &&
    (authMode === 'subscription' ||
      settings.provider === 'local' ||
      (authMode === 'api_key' && settings.key_configured))
  )
}

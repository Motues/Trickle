import { ApiError } from '../api/client'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'

/** Server error codes that carry a stable machine-readable code. */
const CODE_KEYS: Readonly<Record<string, MessageKey>> = {
  geo_already_current: 'errors.geoAlreadyCurrent',
  network: 'errors.network',
  invalid_response: 'errors.invalidResponse',
  aborted: 'errors.uploadCanceled',
  canceled: 'errors.requestCanceled',
  timeout: 'errors.timeout',
}

/**
 * Stable messages from docs/api.md that the dashboard maps to a localized
 * sentence. Unknown messages keep the server text so technical detail is not
 * silently replaced by a generic failure.
 */
const MESSAGE_KEYS: Readonly<Record<string, MessageKey>> = {
  'invalid username or password': 'errors.invalidCredentials',
  'too many failed login attempts': 'errors.tooManyLogins',
  'invalid verification code': 'errors.invalidVerificationCode',
  'invalid or expired login challenge': 'errors.loginChallengeInvalid',
  'too many failed verification attempts': 'errors.tooManyTwoFactorAttempts',
  'current password is required': 'errors.currentPasswordRequired',
  'current password or verification code is required': 'errors.proofRequired',
  'invalid password or verification code': 'errors.invalidPasswordOrCode',
  'two-factor authentication is already enabled': 'errors.twoFactorAlreadyEnabled',
  'two-factor authentication is not enabled': 'errors.twoFactorNotEnabled',
  'two-factor authentication setup has not started': 'errors.twoFactorSetupNotStarted',
  'two-factor authentication is unavailable; use a recovery code or reset it offline':
    'errors.twoFactorUnavailable',
  'two-factor authentication is unavailable; use the current password or reset it offline':
    'errors.twoFactorUnavailablePassword',
  'username already taken': 'errors.usernameTaken',
  'invalid username': 'errors.invalidUsername',
  'current password is incorrect': 'errors.currentPasswordIncorrect',
  'new password must be at least 8 characters': 'errors.passwordTooShort',
  'website not found': 'errors.websiteNotFound',
  'the geoip database is already up to date': 'errors.geoAlreadyCurrent',
  'name is required': 'apiTokens.form.nameRequired',
  'name is longer than 100 characters': 'apiTokens.form.nameTooLong',
  'expiresat must be in the future': 'apiTokens.form.expiresFuture',
  'token is revoked': 'apiTokens.errors.revoked',
  'token is expired': 'apiTokens.errors.expired',
  'password must be at least 8 characters': 'errors.sharePasswordTooShort',
  'invalid password': 'errors.shareInvalidPassword',
  'password required': 'errors.sharePasswordRequired',
  'too many failed password attempts': 'errors.shareTooManyAttempts',
  'share link not found': 'errors.shareNotFound',
  'share link has been revoked': 'errors.shareUnavailable',
  'share link has expired': 'errors.shareUnavailable',
  'share link is revoked': 'errors.shareUnavailable',
  'share link is expired': 'errors.shareUnavailable',
  'filter is fixed by the share link': 'errors.shareFilterFixed',
  'share link name is required': 'share.form.nameRequired',
  'expiresAt must be in the future': 'share.form.expiryFuture',
}

/** Coarse fallbacks for status-only failures (proxy pages, empty bodies). */
const STATUS_KEYS: Readonly<Record<number, MessageKey>> = {
  401: 'errors.unauthorized',
  403: 'errors.forbidden',
  404: 'errors.notFound',
  408: 'errors.requestCanceled',
  413: 'errors.tooLarge',
  429: 'errors.rateLimited',
  500: 'errors.internal',
  502: 'errors.internal',
  503: 'errors.serverBusy',
  504: 'errors.serverBusy',
}

/** Turns an unknown thrown value into a message in the active language. */
export function errorMessage(error: unknown, fallback: MessageKey = 'errors.fallback'): string {
  if (error instanceof ApiError) {
    const codeKey = CODE_KEYS[error.code]
    if (codeKey) return t(codeKey)
    const messageKey = MESSAGE_KEYS[error.message.toLowerCase()]
    if (messageKey) return t(messageKey)
    const statusKey = STATUS_KEYS[error.status]
    if (statusKey) return t(statusKey)
    return error.message || t(fallback)
  }
  return t(fallback)
}

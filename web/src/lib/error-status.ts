import type { ErrorStatus } from '../api/types'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

/** Stable order of the three triage states, matching the API contract. */
export const ERROR_STATUSES: readonly ErrorStatus[] = ['unresolved', 'resolved', 'ignored']

export type ErrorStatusFilter = ErrorStatus | ''

export interface ErrorStatusTab {
  value: ErrorStatusFilter
  labelKey: MessageKey
}

/** The status filter strip: all issues first, then the three concrete states. */
export const ERROR_STATUS_TABS: readonly ErrorStatusTab[] = [
  { value: '', labelKey: 'errorsView.statusAll' },
  { value: 'unresolved', labelKey: 'errorsView.statusUnresolved' },
  { value: 'resolved', labelKey: 'errorsView.statusResolved' },
  { value: 'ignored', labelKey: 'errorsView.statusIgnored' },
]

const STATUS_LABEL_KEYS: Readonly<Record<ErrorStatus, MessageKey>> = {
  unresolved: 'errorsView.statusUnresolved',
  resolved: 'errorsView.statusResolved',
  ignored: 'errorsView.statusIgnored',
}

/** Narrows a query/API string to a known triage status. */
export function isErrorStatus(value: string): value is ErrorStatus {
  return value === 'unresolved' || value === 'resolved' || value === 'ignored'
}

/** Localized label for a status badge or filter chip. */
export function errorStatusLabel(status: ErrorStatus): string {
  return t(STATUS_LABEL_KEYS[status] ?? 'errorsView.statusUnresolved')
}

/** Localized tab definitions; computed lazily so labels follow the locale. */
export function errorStatusTabs(): readonly (ErrorStatusTab & { label: string })[] {
  return ERROR_STATUS_TABS.map((tab) => ({ ...tab, label: t(tab.labelKey) }))
}

export interface ErrorStatusAction {
  /** Target status persisted by the action. */
  status: ErrorStatus
  labelKey: MessageKey
}

const RESOLVE: ErrorStatusAction = { status: 'resolved', labelKey: 'errorsView.actionResolve' }
const IGNORE: ErrorStatusAction = { status: 'ignored', labelKey: 'errorsView.actionIgnore' }
const REOPEN: ErrorStatusAction = { status: 'unresolved', labelKey: 'errorsView.actionReopen' }

/**
 * Actions offered for an issue status: unresolved issues can be resolved or
 * ignored, while resolved/ignored issues can only be reopened. Changing the
 * status never stops collection or rewrites issue rows on new occurrences.
 */
const STATUS_ACTIONS: Readonly<Record<ErrorStatus, readonly ErrorStatusAction[]>> = {
  unresolved: [RESOLVE, IGNORE],
  resolved: [REOPEN],
  ignored: [REOPEN],
}

export function errorStatusActions(status: ErrorStatus): readonly ErrorStatusAction[] {
  return STATUS_ACTIONS[status] ?? [REOPEN]
}

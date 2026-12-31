import { commonZh } from './zh-CN/common'
import { authZh } from './zh-CN/auth'
import { shellZh } from './zh-CN/shell'
import { sitesZh } from './zh-CN/sites'
import { siteSettingsZh } from './zh-CN/siteSettings'
import { overviewZh } from './zh-CN/overview'
import { realtimeZh } from './zh-CN/realtime'
import { eventsZh } from './zh-CN/events'
import { sessionsZh } from './zh-CN/sessions'
import { vitalsZh } from './zh-CN/vitals'
import { utmZh } from './zh-CN/utm'
import { aiZh } from './zh-CN/ai'
import { systemSettingsZh } from './zh-CN/systemSettings'
import { apiTokensZh } from './zh-CN/apiTokens'
import { accountZh } from './zh-CN/account'
import { componentsZh } from './zh-CN/components'
import { dateRangeZh } from './zh-CN/dateRange'
import { errorsZh } from './zh-CN/errors'
import { formatZh } from './zh-CN/format'
import { shareZh } from './zh-CN/share'
import { segmentsZh } from './zh-CN/segments'
import { annotationsZh } from './zh-CN/annotations'
import { webhooksZh } from './zh-CN/webhooks'
import { errorsViewZh } from './zh-CN/errorsView'
import { filterRulesZh } from './zh-CN/filterRules'
import { visitorsZh } from './zh-CN/visitors'
import { reportsZh } from './zh-CN/reports'

import { commonEn } from './en/common'
import { authEn } from './en/auth'
import { shellEn } from './en/shell'
import { sitesEn } from './en/sites'
import { siteSettingsEn } from './en/siteSettings'
import { overviewEn } from './en/overview'
import { realtimeEn } from './en/realtime'
import { eventsEn } from './en/events'
import { sessionsEn } from './en/sessions'
import { vitalsEn } from './en/vitals'
import { utmEn } from './en/utm'
import { aiEn } from './en/ai'
import { systemSettingsEn } from './en/systemSettings'
import { apiTokensEn } from './en/apiTokens'
import { accountEn } from './en/account'
import { componentsEn } from './en/components'
import { dateRangeEn } from './en/dateRange'
import { errorsEn } from './en/errors'
import { formatEn } from './en/format'
import { shareEn } from './en/share'
import { segmentsEn } from './en/segments'
import { annotationsEn } from './en/annotations'
import { webhooksEn } from './en/webhooks'
import { errorsViewEn } from './en/errorsView'
import { filterRulesEn } from './en/filterRules'
import { visitorsEn } from './en/visitors'
import { reportsEn } from './en/reports'

/**
 * The Simplified Chinese catalog is the source of truth: every other locale is
 * typed against its key union, so a missing or misspelled translation is a
 * compile error instead of an untranslated label at runtime.
 */
export const zhCN = {
  ...commonZh,
  ...authZh,
  ...shellZh,
  ...sitesZh,
  ...siteSettingsZh,
  ...overviewZh,
  ...realtimeZh,
  ...eventsZh,
  ...sessionsZh,
  ...vitalsZh,
  ...utmZh,
  ...aiZh,
  ...systemSettingsZh,
  ...apiTokensZh,
  ...accountZh,
  ...componentsZh,
  ...dateRangeZh,
  ...errorsZh,
  ...formatZh,
  ...shareZh,
  ...segmentsZh,
  ...annotationsZh,
  ...webhooksZh,
  ...errorsViewZh,
  ...filterRulesZh,
  ...visitorsZh,
  ...reportsZh,
}

export type MessageKey = keyof typeof zhCN

export const en: Record<MessageKey, string> = {
  ...commonEn,
  ...authEn,
  ...shellEn,
  ...sitesEn,
  ...siteSettingsEn,
  ...overviewEn,
  ...realtimeEn,
  ...eventsEn,
  ...sessionsEn,
  ...vitalsEn,
  ...utmEn,
  ...aiEn,
  ...systemSettingsEn,
  ...apiTokensEn,
  ...accountEn,
  ...componentsEn,
  ...dateRangeEn,
  ...errorsEn,
  ...formatEn,
  ...shareEn,
  ...segmentsEn,
  ...annotationsEn,
  ...webhooksEn,
  ...errorsViewEn,
  ...filterRulesEn,
  ...visitorsEn,
  ...reportsEn,
}

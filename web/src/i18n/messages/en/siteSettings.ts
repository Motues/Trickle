export const siteSettingsEn = {
  'siteSettings.loading': 'Loading website',
  'siteSettings.loadingHint': 'Fetching the website configuration…',
  'siteSettings.info.title': 'Website details',
  'siteSettings.info.hint':
    'The name, domain and timezone can be changed at any time without affecting existing data.',
  'siteSettings.form.name': 'Website name',
  'siteSettings.form.domain': 'Domain',
  'siteSettings.form.domainHintPrefix':
    'Used for display and for matching the website by domain; leave empty if unused. Separate multiple domains with commas; ',
  'siteSettings.form.domainHintSuffix': ' matches subdomains.',
  'siteSettings.form.timezone': 'Timezone',
  'siteSettings.form.timezoneHint': 'Daily and hourly report buckets use this timezone.',
  'siteSettings.save': 'Save changes',
  'siteSettings.revert': 'Discard changes',
  'siteSettings.nameRequired': 'Website name cannot be empty',
  'siteSettings.saved': 'Website details saved',
  'siteSettings.saveFailed': 'Failed to save',
  'siteSettings.siteId': 'Website ID: ',
  'siteSettings.copyId': 'Copy ID',
  'siteSettings.idCopied': 'Website ID copied',
  'siteSettings.copyFailed': 'Copy failed. Select the text and copy it manually.',
  'siteSettings.createdAt': 'Created {date}',
  'siteSettings.tracking.title': 'Tracking code',
  'siteSettings.tracking.hint': 'Add this snippet to the <head> of every page on your website.',
  'siteSettings.tracking.copy': 'Copy snippet',
  'siteSettings.tracking.copied': 'Tracking code copied',
  'siteSettings.tracking.modeAria': 'Website identification method',
  'siteSettings.tracking.byDomain': 'By domain',
  'siteSettings.tracking.byDomainTitle': 'The server matches the website by page domain',
  'siteSettings.tracking.byDomainDisabled': 'Add a domain in the website details first',
  'siteSettings.tracking.byDomainNote': 'No data-website-id needed',
  'siteSettings.tracking.byId': 'By website ID',
  'siteSettings.tracking.byIdNote': 'Pins the exact website',
  'siteSettings.tracking.domainPrefix': 'The script has no ',
  'siteSettings.tracking.domainMiddle':
    ', so the server matches the page hostname against the website domain ',
  'siteSettings.tracking.domainSuffix': '. Domain changes take effect within 60 seconds.',
  'siteSettings.tracking.idPrefix': 'The script pins the website with ',
  'siteSettings.tracking.idSuffix':
    ' and works when several websites share one domain or pages are served from a domain that is not listed.',
  'siteSettings.tracking.autoCollect':
    'The script automatically collects pageviews and custom events; performance data is only collected after performance collection is enabled.',
  'siteSettings.tracking.optionsAria': 'Tracking code options',
  'siteSettings.tracking.optionsHint':
    'These switches only affect the generated snippet and are not saved; they reset to off when you switch websites.',
  'siteSettings.tracking.performance.label': 'Performance collection',
  'siteSettings.tracking.performance.hint':
    'Off by default. When enabled, adds data-performance="true" to the script so Core Web Vitals are collected.',
  'siteSettings.tracking.errors.label': 'Error collection',
  'siteSettings.tracking.errors.hint':
    'Off by default. The server must also set TRICKLE_ERRORS_ENABLED=true before browser errors are stored.',
  'siteSettings.tracking.doNotTrack.label': 'Respect browser DNT',
  'siteSettings.tracking.doNotTrack.hint':
    'When enabled, the script skips tracking when the browser sends DNT.',
  'siteSettings.tracking.excludeSearch.label': 'Exclude URL query parameters',
  'siteSettings.tracking.excludeSearch.hint':
    'When enabled, reported URLs omit the query string (the part after ?).',
  'siteSettings.tracking.excludeHash.label': 'Exclude URL hash',
  'siteSettings.tracking.excludeHash.hint':
    'When enabled, reported URLs omit the hash fragment (the part after #).',
  'siteSettings.data.title': 'Data',
  'siteSettings.data.hint': 'Export event details for the current time range.',
  'siteSettings.data.range': 'Export range: ',
  'siteSettings.data.hintDetail':
    'The CSV includes a UTF-8 BOM and opens directly in Excel; exports are not limited by pagination.',
  'siteSettings.data.export': 'Export CSV',
  'siteSettings.danger.title': 'Danger zone',
  'siteSettings.danger.hint': 'The actions below cannot be undone. Proceed with care.',
  'siteSettings.danger.reset.title': 'Reset data',
  'siteSettings.danger.reset.hint':
    'Delete all events and sessions of this website; the website itself is kept.',
  'siteSettings.danger.reset.action': 'Reset data',
  'siteSettings.danger.reset.confirm': 'Reset',
  'siteSettings.danger.reset.success': 'Website data reset',
  'siteSettings.danger.reset.failed': 'Reset failed',
  'siteSettings.danger.reset.prefix': 'All events and sessions of ',
  'siteSettings.danger.reset.suffix': ' will be permanently deleted.',
  'siteSettings.danger.reset.note':
    'The website settings and tracking code keep working, but historical stats cannot be recovered.',
  'siteSettings.danger.delete.title': 'Delete website',
  'siteSettings.danger.delete.hint':
    'Moves the website to the recycle bin. Its events and sessions are kept until you restore it or delete it permanently there.',
  'siteSettings.danger.delete.action': 'Delete website',
  'siteSettings.danger.delete.confirm': 'Delete',
  'siteSettings.danger.delete.success': 'Website deleted',
  'siteSettings.danger.delete.failed': 'Delete failed',
  'siteSettings.danger.delete.prefix': 'Delete the website ',
  'siteSettings.danger.delete.suffix': '?',
  'siteSettings.danger.delete.note':
    'The website leaves the list and moves to the recycle bin; restore it there if you change your mind.',
  'siteSettings.working': 'Working…',
}

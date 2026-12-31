import type { reportsZh } from '../zh-CN/reports'

export const reportsEn: Record<keyof typeof reportsZh, string> = {
  'reports.title': 'More reports',
  'reports.description':
    'Break down pageviews and visitors by entry page, exit page, screen, language, and hostname. Click a row to apply a filter, or open a dimension directly from a link.',
  'reports.tabsAria': 'Report dimensions',
  'reports.col.value': 'Value',
  'reports.sortedByPageviews': 'Ordered by pageviews',
  'reports.searchPlaceholder': 'Search {dimension}',
  'reports.searchAria': 'Search {dimension}',
  'reports.filterBy': 'Filter by this value: {value}',
  'reports.removeFilter': 'Click again to remove the filter: {value}',
  'reports.clearSearch': 'Clear search',
  'reports.clearAll': 'Clear filters and search',
  'reports.pageIndicator': 'Page {page}',
  'reports.loadFailed': 'Failed to load report data',
  'reports.siteLoadFailed': 'Failed to load website',
  'reports.empty.title': 'No data in this range',
  'reports.empty.description':
    'This dimension is collected with pageviews and appears here once data arrives.',
  'reports.empty.filteredTitle': 'No data matches the current filters',
  'reports.empty.filteredDescription':
    'Try another search term, clear the filters, or widen the date range.',
  'reports.empty.clearFilters': 'Clear filters and search',
}

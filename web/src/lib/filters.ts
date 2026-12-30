import type { Category, Finding, Severity } from '../api/types'

export const SEVERITIES: Severity[] = ['high', 'medium', 'low', 'info']
export const CATEGORIES: Category[] = [
  'color',
  'typography',
  'spacing',
  'layout',
  'content',
  'missing',
  'extra',
  'unknown',
]

export interface Filters {
  query: string
  /** Empty means all. */
  severities: Severity[]
  category: Category | ''
}

export const NO_FILTERS: Filters = { query: '', severities: [], category: '' }

const haystack = (f: Finding) =>
  [
    f.id,
    f.title,
    f.category,
    f.reference?.selector,
    f.target?.selector,
    f.reference?.text,
    f.target?.text,
    f.cause.selector,
    f.cause.property,
    f.cause.summary,
    ...f.styles.map((s) => s.property),
  ]
    .filter(Boolean)
    .join('\n')
    .toLowerCase()

const matchesQuery = (f: Finding, query: string) => {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (!words.length) return true
  const text = haystack(f)
  return words.every((w) => text.includes(w))
}
const matchesSeverity = (f: Finding, s: Severity[]) => !s.length || s.includes(f.severity)
const matchesCategory = (f: Finding, c: Category | '') => !c || f.category === c

export const applyFilters = (findings: Finding[], filters: Filters) =>
  findings.filter(
    (f) =>
      matchesQuery(f, filters.query) &&
      matchesSeverity(f, filters.severities) &&
      matchesCategory(f, filters.category),
  )

/** Each count honours the other filters, so it is the number of rows a click would show. */
export function countFilters(findings: Finding[], filters: Filters) {
  const severities: Record<Severity, number> = { high: 0, medium: 0, low: 0, info: 0 }
  const categories = Object.fromEntries(CATEGORIES.map((c) => [c, 0])) as Record<Category, number>
  let allCategories = 0
  for (const f of findings) {
    if (!matchesQuery(f, filters.query)) continue
    if (matchesCategory(f, filters.category)) severities[f.severity]++
    if (matchesSeverity(f, filters.severities)) {
      categories[f.category]++
      allCategories++
    }
  }
  return { severities, categories, allCategories }
}

/** The id to select when moving through the visible list; wraps around. */
export function neighbour(ids: string[], current: string | null, direction: 1 | -1): string | null {
  if (!ids.length) return null
  const index = current === null ? -1 : ids.indexOf(current)
  if (index < 0) return (direction > 0 ? ids[0] : ids.at(-1)) ?? null
  return ids[(index + direction + ids.length) % ids.length] ?? null
}

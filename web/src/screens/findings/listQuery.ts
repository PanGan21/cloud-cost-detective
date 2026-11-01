import type { Confidence, FindingsQuery, FindingTab } from '../../api/types.ts';
import { firstValue, type RawSearch } from '../../state/url.ts';
import { FINDING_TABS } from './findingText.ts';

// Cost increases come from the anomaly rules, potential savings from the optimization rules (section 13.5.5).
export const FINDING_TYPES = ['increase', 'savings'] as const satisfies readonly NonNullable<FindingsQuery['type']>[];
type FindingTypeFilter = (typeof FINDING_TYPES)[number];
// "low or higher" is every finding, so the filter offers only the two levels that remove findings.
export const CONFIDENCE_FILTERS = ['medium', 'high'] as const satisfies readonly Confidence[];
const CURRENCY = /^[A-Z]{3}$/;

// The Findings list in the URL: /findings?status=&type=&confidence=&currency= (section 13.9.2).
export interface FindingsListState {
  tab: FindingTab;
  type: FindingTypeFilter | undefined;
  confidence: Confidence | undefined;
  currency: string | undefined;
}

function pick<T extends string>(allowed: readonly T[], value: string | undefined): T | undefined {
  return allowed.find((item) => item === value);
}

export function parseListState(search: RawSearch): FindingsListState {
  // A currency code in lowercase, for example usd, names the same currency.
  const currency = firstValue(search, 'currency')?.toUpperCase();
  return {
    tab: pick(FINDING_TABS, firstValue(search, 'status')) ?? 'open',
    type: pick(FINDING_TYPES, firstValue(search, 'type')),
    confidence: pick(CONFIDENCE_FILTERS, firstValue(search, 'confidence')),
    currency: currency !== undefined && CURRENCY.test(currency) ? currency : undefined,
  };
}

export function listSearch(state: FindingsListState): RawSearch {
  const search: RawSearch = {};
  if (state.tab !== 'open') search.status = state.tab;
  if (state.type !== undefined) search.type = state.type;
  if (state.confidence !== undefined) search.confidence = state.confidence;
  if (state.currency !== undefined) search.currency = state.currency;
  return search;
}

export function hasFilters(state: FindingsListState): boolean {
  return state.type !== undefined || state.confidence !== undefined || state.currency !== undefined;
}

export function toFindingsQuery(state: FindingsListState, limit: number): FindingsQuery {
  const query: FindingsQuery = { status: state.tab, limit };
  if (state.type !== undefined) query.type = state.type;
  if (state.confidence !== undefined) query.min_confidence = state.confidence;
  if (state.currency !== undefined) query.currency = state.currency;
  return query;
}

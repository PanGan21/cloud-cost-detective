import type { FindingHistoryEntry, FindingSummary, FindingTab, ReviewEvent, Rule, RuleRun, Scope, Suppression } from '../../api/types.ts';
import type { Formatters } from '../../format/useFormat.ts';
import { dimensionName, keyLabel } from '../../i18n/labels.ts';
import type { Translate } from '../../i18n/t.ts';
import { href } from '../../state/url.ts';

export const FINDING_TABS: readonly FindingTab[] = ['open', 'acknowledged', 'dismissed', 'resolved', 'ended'];

export function findingHref(key: string): string {
  return `/findings/${encodeURIComponent(key)}`;
}

// The settings of one rule. The Rules section scrolls to it and focuses its switch.
export function ruleSettingsHref(ruleId: string): string {
  return `/settings#${ruleAnchor(ruleId)}`;
}

export function ruleAnchor(ruleId: string): string {
  return `rule-${ruleId.replaceAll('.', '-')}`;
}

export function findingsHref(currency?: string): string {
  return href('/findings', currency === undefined ? {} : { currency });
}

// "service is Object Storage, currency is USD". An empty scope is all costs.
export function scopeText(scope: Scope, t: Translate, format: Formatters): string {
  const parts = (scope.filters ?? []).map((filter) => {
    const values = (filter.values ?? []).map((value) => keyLabel(filter.dimension, { kind: 'value', value }, t));
    if (filter.missing === true) values.push(keyLabel(filter.dimension, { kind: 'missing' }, t));
    return t('scope.filter', { dimension: dimensionName(filter.dimension, t), values: format.list(values, 'disjunction') });
  });
  const currencies = scope.currencies ?? [];
  if (currencies.length > 0) {
    parts.push(t('scope.filter', { dimension: dimensionName('currency', t), values: format.list(currencies, 'disjunction') }));
  }
  return parts.length === 0 ? t('scope.all') : format.list(parts, 'unit');
}

// The days of an event, or undefined for a finding of a continuous rule.
export function eventText(finding: FindingSummary, format: Formatters): string | undefined {
  if (finding.event_start === undefined) return undefined;
  const end = finding.event_end ?? finding.event_start;
  return end === finding.event_start ? format.dateWithYear(end) : format.period({ from: finding.event_start, to: end });
}

// The reason of a dismissal in words, or the note of the reason "other". Undefined for a review with no reason.
export function reasonText(event: ReviewEvent, t: Translate): string | undefined {
  if (event.reason === undefined) return undefined;
  return event.reason === 'other' && event.note !== undefined ? event.note : t('dismiss.reason.word', { reason: event.reason });
}

// What a suppression does to future findings. A deleted or ended suppression gives no expiry.
export function hiddenText(suppression: Suppression | undefined, t: Translate, format: Formatters): string {
  if (suppression === undefined) return t('finding.hidden');
  if (suppression.expires_at === undefined) return t('finding.hiddenNoExpiry');
  return t('finding.hiddenUntil', { date: format.instantDate(suppression.expires_at) });
}

// Only the latest review action that is not undone can be undone. It also gives the date of the review status.
export function latestReview(history: readonly FindingHistoryEntry[]): ReviewEvent | undefined {
  return history.flatMap((entry) => (entry.review === undefined || entry.review.undone_at !== undefined ? [] : [entry.review])).at(-1);
}

// A rule whose latest run skipped it, for example for missing data or because it is turned off.
export function didNotRun(rule: Rule): rule is Rule & { last_run: RuleRun } {
  return rule.last_run !== undefined && rule.last_run.status !== 'evaluated';
}

// What the latest run of an enabled rule did not examine. Empty when it examined all data.
export function skippedData(rule: Rule): readonly string[] {
  return rule.enabled ? (rule.last_run?.notes ?? []) : [];
}

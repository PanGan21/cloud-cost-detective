import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { BreakdownRequest } from '../../api/types.ts';
import { ShareBar } from '../../charts/ShareBar.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { compareDecimals } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
import { dimensionName, keyLabel } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { tagDimension } from '../../state/dimensions.ts';
import { filterForKey, otherFilter } from '../../state/exploreQuery.ts';
import { LoadingSlot } from './LoadingSlot.tsx';
import { exploreHref, pickGroup, taggedShare, type OverviewState } from './model.ts';
import styles from './Overview.module.css';

const TOP_N = 3;
const TAG_NOTE_LIMIT = '0.5';

export function WhereMoneyGoes({ state }: { state: OverviewState }) {
  const t = useT();
  const tagKey = state.coverage.tag_keys[0];
  const dimensions = ['service', 'billing_account', ...(tagKey === undefined ? [] : [tagDimension(tagKey)])];
  return (
    <section className="section">
      <div className="section-header">
        <h2 className="section-heading">{t('overview.whereMoneyGoes')}</h2>
        <AppLink href={exploreHref(state, [])}>{t('overview.exploreAll')}</AppLink>
      </div>
      {dimensions.map((dimension, index) => (
        <ShareRow key={dimension} state={state} dimension={dimension} isTag={tagKey !== undefined && index === dimensions.length - 1} first={index === 0} />
      ))}
    </section>
  );
}

function ShareRow({ state, dimension, isTag, first }: { state: OverviewState; dimension: string; isTag: boolean; first: boolean }) {
  const t = useT();
  const format = useFormat();
  const request: BreakdownRequest = {
    period: state.period,
    measure: state.measure,
    tag_values: 'as_charged',
    dimension,
    top_n: TOP_N,
  };
  const breakdown = useAnalytics('breakdown', api.breakdown, request, true);
  if (breakdown.isPending || breakdown.isError) return <LoadingSlot query={breakdown} className={styles.shareLoading} />;
  const group = pickGroup(breakdown.data.groups, state.currency);
  // With no cost in the period, all rows are empty, so the first one says what to do.
  if (group === undefined) return first ? <p>{t('overview.noShares', { currency: state.currency, period: format.period(state.period) })}</p> : null;
  const tagged = isTag ? taggedShare(group.rows) : undefined;
  const bar = (
    <ShareBar
      title={t('overview.byDimension', { dimension: dimensionName(dimension, t) })}
      segments={group.rows.map((row) => {
        // "Other" is every value without a segment of its own, so its filter leaves out the shown values.
        const keys = group.rows.map((item) => item.key);
        const filter =
          row.key.kind === 'other'
            ? otherFilter(
                dimension,
                keys,
                keys.some((key) => key.kind === 'missing'),
              )
            : filterForKey(dimension, row.key);
        return {
          id: `${row.key.kind}:${row.key.value ?? ''}`,
          label: keyLabel(dimension, row.key, t),
          share: row.share,
          href: filter === undefined ? undefined : exploreHref(state, [filter]),
        };
      })}
    />
  );
  return (
    <div className={cx(styles.shareRow, breakdown.isPlaceholderData && styles.stale)}>
      {bar}
      {tagged === undefined || compareDecimals(tagged, TAG_NOTE_LIMIT) >= 0 ? null : (
        <p className="small-note">{t('overview.tagNote', { percent: format.percent(tagged) })}</p>
      )}
    </div>
  );
}

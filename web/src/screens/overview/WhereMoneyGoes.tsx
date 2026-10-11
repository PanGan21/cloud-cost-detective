import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { BreakdownRequest } from '../../api/types.ts';
import { ShareBar } from '../../charts/ShareBar.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { compareDecimals } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
import { dimensionName, keyLabel } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { tagDimension } from '../../state/dimensions.ts';
import { filterForKey } from '../../state/exploreQuery.ts';
import { exploreHref, pickGroup, type OverviewState } from './model.ts';

const TOP_N = 3;
const TAG_NOTE_LIMIT = '0.5';

export function WhereMoneyGoes({ state }: { state: OverviewState }) {
  const t = useT();
  const format = useFormat();
  const tagKey = state.coverage.tag_keys[0];
  const tagShare = state.coverage.currencies
    .find((item) => item.currency === state.currency)
    ?.tag_shares.find((share) => share.key === tagKey)?.share;
  const dimensions = ['service', 'billing_account', ...(tagKey === undefined ? [] : [tagDimension(tagKey)])];
  return (
    <section className="section">
      <div className="section-header">
        <h2 className="section-heading">{t('overview.whereMoneyGoes')}</h2>
        <AppLink href={exploreHref(state, [])}>{t('overview.exploreAll')}</AppLink>
      </div>
      {dimensions.map((dimension) => (
        <ShareRow key={dimension} state={state} dimension={dimension} />
      ))}
      {tagShare !== undefined && compareDecimals(tagShare, TAG_NOTE_LIMIT) < 0 ? (
        <p className="small-note">{t('overview.tagNote', { percent: format.percent(tagShare) })}</p>
      ) : null}
    </section>
  );
}

function ShareRow({ state, dimension }: { state: OverviewState; dimension: string }) {
  const t = useT();
  const request: BreakdownRequest = {
    period: state.period,
    measure: state.measure,
    tag_values: 'as_charged',
    dimension,
    top_n: TOP_N,
  };
  const breakdown = useAnalytics('breakdown', api.breakdown, request);
  if (breakdown.isPending) return <p>{t('common.loading')}</p>;
  if (breakdown.isError) return <ProblemNote error={breakdown.error} />;
  const group = pickGroup(breakdown.data.groups, state.currency);
  if (group === undefined) return null;
  return (
    <ShareBar
      title={t('overview.byDimension', { dimension: dimensionName(dimension, t) })}
      segments={group.rows.map((row) => {
        const filter = filterForKey(dimension, row.key);
        return {
          id: `${row.key.kind}:${row.key.value ?? ''}`,
          label: keyLabel(dimension, row.key, t),
          share: row.share,
          href: filter === undefined ? undefined : exploreHref(state, [filter]),
        };
      })}
    />
  );
}

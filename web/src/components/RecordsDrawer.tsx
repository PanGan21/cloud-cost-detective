import { useInfiniteQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../api/endpoints.ts';
import type { CostKind, CostRecord, Measure, Money, Period, RecordsRequest } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from '../state/announce.ts';
import { nextDimension } from '../state/dimensions.ts';
import { DEFAULT_EXPLORE_QUERY, exploreSearch, type QueryFilter } from '../state/exploreQuery.ts';
import { rangeToken } from '../state/periods.ts';
import { decodeRecordsTarget, type RecordsTarget } from '../state/records.ts';
import { href, useOverlayParam } from '../state/url.ts';
import { Amount } from './Amount.tsx';
import { AppLink } from './AppLink.tsx';
import { Drawer } from './Drawer.tsx';
import { explainError } from './explainError.ts';
import { ProblemNote } from './ProblemNote.tsx';
import styles from './RecordsDrawer.module.css';
import { cx } from './cx.ts';
import { TableFrame } from './TableFrame.tsx';

const PAGE_SIZE = 100;

function costOf(cost: Pick<CostRecord, 'billed_cost' | 'effective_cost' | 'list_cost'>, measure: Measure): Money | undefined {
  if (measure === 'billed') return cost.billed_cost;
  if (measure === 'list') return cost.list_cost;
  return cost.effective_cost;
}

// A charge longer than one day counts only its days inside the period, so the records add up to the amount in the heading.
function recordAmounts(record: CostRecord, measure: Measure): { part: Money | undefined; full: Money | undefined } {
  const full = costOf(record, measure);
  const part = record.period_cost === undefined ? full : costOf(record.period_cost, measure);
  return { part, full: part?.amount === full?.amount ? undefined : full };
}

// Explore with the scope of the records. A filter that leaves values out, such as the one of an "other" row,
// also sets the dimension, so Explore lists the values that the records hold.
function exploreHref(target: RecordsTarget, period: Period): string {
  const all = target.scope.filters ?? [];
  const excluded = all.find((filter) => filter.exclude === true);
  const filters: QueryFilter[] = all.map((filter) => ({
    dimension: filter.dimension,
    values: filter.values ?? [],
    missing: filter.missing === true,
    ...(filter.exclude === true ? { exclude: true } : {}),
  }));
  const by = excluded?.dimension ?? nextDimension('', filters.map((filter) => filter.dimension)) ?? 'sku';
  return href(
    '/explore',
    exploreSearch({
      ...DEFAULT_EXPLORE_QUERY,
      measure: target.measure,
      by,
      period: rangeToken(period),
      compare: 'none',
      filters,
      costKinds: target.scope.cost_kinds ?? [],
      tagValues: target.tagValues,
    }),
  );
}

export function RecordsDrawer() {
  const overlay = useOverlayParam('records');
  const target = overlay.value === undefined ? undefined : decodeRecordsTarget(overlay.value);
  if (overlay.value === undefined) return null;
  return <RecordsPanel key={overlay.value} target={target} onClose={overlay.close} />;
}

function RecordsPanel({ target, onClose }: { target: RecordsTarget | undefined; onClose: () => void }) {
  const t = useT();
  const format = useFormat();
  const announce = useAnnounce();
  const [periodIndex, setPeriodIndex] = useState(0);
  const [downloading, setDownloading] = useState(false);

  if (target === undefined) {
    return (
      <Drawer title={t('records.title')} onClose={onClose}>
        <p>{t('records.badLink')}</p>
      </Drawer>
    );
  }
  const period = target.periods[periodIndex] ?? target.periods[0];
  if (period === undefined) return null;
  const totals = target.periodAmounts;
  // An amount that is one of the totals, such as the value of an evidence item, shows the total of the selected period.
  const amount = target.amount;
  const amountIsTotal = amount !== null && totals !== undefined && totals.some((total) => total.amount === amount.amount);
  const periodAmount = amountIsTotal ? totals[periodIndex] : undefined;

  const download = async () => {
    if (downloading) return;
    setDownloading(true);
    try {
      const name = await api.downloadRecords({ scope: target.scope, tag_values: target.tagValues, period });
      announce(t('records.downloaded', { name }));
    } catch (error) {
      announce(explainError(error, t).detail);
    } finally {
      setDownloading(false);
    }
  };

  return (
    <Drawer
      // A target with two periods is a change, so it keeps its "+" or "−".
      title={
        periodAmount !== undefined ? (
          <Amount money={periodAmount} kind={target.costKind} />
        ) : target.amount === null ? (
          (target.title ?? t('records.title'))
        ) : (
          <Amount money={target.amount} kind={target.costKind} signed={target.periods.length > 1} />
        )
      }
      onClose={onClose}
      footer={
        <div className="actions">
          <AppLink className="button" href={exploreHref(target, period)}>
            {t('records.openInExplore')}
          </AppLink>
          {/* aria-disabled keeps focus on the button while it waits, so the drawer keeps its keys. */}
          {/* The file holds the records of the selected period, so the button names it when there are two. */}
          <button type="button" className="button" onClick={() => void download()} aria-disabled={downloading}>
            {target.periods.length > 1 ? t('records.downloadCsvFor', { period: format.period(period) }) : t('records.downloadCsv')}
          </button>
        </div>
      }
    >
      <div className={styles.context}>
        {target.context.map((line) => (
          <p key={line}>{line}</p>
        ))}
      </div>
      {target.periods.length > 1 ? (
        <PeriodTabs
          periods={target.periods}
          totals={totals}
          costKind={target.costKind}
          selected={periodIndex}
          onSelect={setPeriodIndex}
        />
      ) : null}
      <RecordsList key={periodIndex} target={target} period={period} />
      {target.ref === null ? null : (
        <details className={styles.query}>
          <summary>{t('records.query')}</summary>
          <p className="mono">{`${target.ref.function}(${JSON.stringify(target.ref.params)})`}</p>
        </details>
      )}
    </Drawer>
  );
}

interface PeriodTabsProps {
  periods: Period[];
  totals: Money[] | undefined;
  costKind: CostKind;
  selected: number;
  onSelect: (index: number) => void;
}

// One button for each period of a change, with the total of that period.
function PeriodTabs({ periods, totals, costKind, selected, onSelect }: PeriodTabsProps) {
  const format = useFormat();
  const t = useT();
  return (
    <div className="actions" role="group" aria-label={t('records.periodChoice')}>
      {periods.map((period, index) => (
        <button
          key={`${period.from}${period.to}`}
          type="button"
          className="button"
          aria-pressed={index === selected}
          onClick={() => {
            onSelect(index);
          }}
        >
          {format.period(period)}
          {totals?.[index] === undefined ? null : (
            <>
              {': '}
              <Amount money={totals[index]} kind={costKind} />
            </>
          )}
        </button>
      ))}
    </div>
  );
}

function RecordsList({ target, period }: { target: RecordsTarget; period: Period }) {
  const t = useT();
  const format = useFormat();
  const request: RecordsRequest = { scope: target.scope, tag_values: target.tagValues, period, limit: PAGE_SIZE };
  const records = useInfiniteQuery({
    queryKey: ['analytics', 'records', request],
    queryFn: ({ pageParam }) => api.records(pageParam === '' ? request : { ...request, cursor: pageParam }),
    initialPageParam: '',
    getNextPageParam: (page) => page.next_cursor,
  });

  if (records.isPending) return <p>{t('common.loading')}</p>;
  if (records.isError) return <ProblemNote error={records.error} />;

  const first = records.data.pages[0];
  const rows = records.data.pages.flatMap((page) => page.records);
  return (
    <>
      {rows.length === 0 && target.emptyText !== undefined ? null : <p>{t('records.count', { count: first?.total_count ?? 0 })}</p>}
      {rows.length === 0 ? (
        <p>{target.emptyText ?? t('records.empty')}</p>
      ) : (
        <TableFrame label={t('table.records')}>
          <table className="ledger stack-table">
            <thead>
              <tr>
                <th scope="col" className={styles.fit}>
                  {t('records.date')}
                </th>
                <th scope="col" className={styles.text}>
                  {t('records.resource')}
                </th>
                <th scope="col" className={styles.text}>
                  {t('records.sku')}
                </th>
                <th scope="col" className={cx('number', styles.fit)}>
                  {t('records.amount')}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((record) => {
                const { part, full } = recordAmounts(record, target.measure);
                return (
                  <tr key={record.id}>
                    <td data-label={t('records.date')} className={styles.fit}>
                      {format.date(record.charge_date)}
                    </td>
                    <td data-label={t('records.resource')} className={styles.text}>
                      <IdText text={record.resource_name ?? record.resource_id ?? t('records.noResource')} />
                    </td>
                    <td data-label={t('records.sku')} className={cx('mono', styles.sku, styles.text)}>
                      <IdText text={record.sku_id ?? '–'} />
                    </td>
                    <td data-label={t('records.amount')} className={cx('number', styles.fit)}>
                      {part === undefined ? (
                        '–'
                      ) : (
                        <span className={styles.amount}>
                          <Amount money={part} kind={record.cost_kind} mono />
                          {full === undefined ? null : (
                            <span className={styles.full}>{t('records.ofFull', { amount: format.money(full) })}</span>
                          )}
                        </span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableFrame>
      )}
      {records.hasNextPage ? (
        <button
          type="button"
          className="button"
          onClick={() => {
            if (!records.isFetchingNextPage) void records.fetchNextPage();
          }}
          aria-disabled={records.isFetchingNextPage}
        >
          {t('records.showMore')}
        </button>
      ) : null}
      <div className={styles.sources}>
        {(first?.sources ?? []).map((source) => (
          <div key={source.import_id}>
            <p>
              {source.first_row === source.last_row
                ? t('records.sourceRow', { name: source.source_name, row: format.count(source.first_row) })
                : t('records.source', {
                    name: source.source_name,
                    first: format.count(source.first_row),
                    last: format.count(source.last_row),
                  })}
            </p>
            <p className="small-note">
              {source.mapping_profile_name === undefined
                ? t('records.imported', { date: format.instantDate(source.imported_at) })
                : t('records.importedWithProfile', {
                    date: format.instantDate(source.imported_at),
                    profile: source.mapping_profile_name,
                  })}
            </p>
          </div>
        ))}
      </div>
    </>
  );
}

// IDs never break at their hyphens. A long ID ends with an ellipsis and shows in full on hover.
function IdText({ text }: { text: string }) {
  return (
    <span className={styles.id} title={text}>
      {text}
    </span>
  );
}

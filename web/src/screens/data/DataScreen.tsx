import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useConnections, useCoverage, useImports, useMappings } from '../../api/queries.ts';
import type { AccountCoverage, Coverage, ImportSummary, Period } from '../../api/types.ts';
import { CoverageBar } from '../../charts/CoverageBar.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { addDays, dayCount } from '../../format/dates.ts';
import { keepTogether } from '../../format/text.ts';
import { DEFAULT_EXPLORE_QUERY, exploreSearch, type QueryFilter } from '../../state/exploreQuery.ts';
import { tagDimension } from '../../state/dimensions.ts';
import { rangeToken } from '../../state/periods.ts';
import { href } from '../../state/url.ts';
import styles from './Data.module.css';
import { IMPORT_STATE_LABELS, UNFINISHED, WITHOUT_RECORDS } from './importLabels.ts';
import { cx } from '../../components/cx.ts';
import { TableFrame } from '../../components/TableFrame.tsx';
import { ConnectionsSection } from './ConnectionsSection.tsx';
import { monthRanges, monthsText } from './connectionText.ts';

// Data answers "What data does the tool have, and where did it come from?" (section 13.5.9).
export function DataScreen() {
  const t = useT();
  const coverage = useCoverage();
  const imports = useImports();
  const mappings = useMappings();
  const connections = useConnections();
  // The sections below the coverage appear together when all data is there, so that nothing moves down as it loads.
  const loaded = !coverage.isPending && !imports.isPending && !mappings.isPending && !connections.isPending;
  return (
    <div className="page">
      <div className="section-header">
        <h1 className="screen-title">{t('data.title')}</h1>
        <AppLink href="/import" className="button button-primary">
          {t('data.importFile')}
        </AppLink>
      </div>
      <CoverageSection />
      {loaded ? (
        <>
          <ImportsSection />
          <ConnectionsSection />
          {coverage.data !== undefined && hasObservations(coverage.data) ? (
            <MatchingSection coverage={coverage.data} />
          ) : null}
          <ProfilesSection />
        </>
      ) : null}
    </div>
  );
}

// Explore by day over a date range with one filter, so that the user sees the effect of a coverage gap.
function exploreHref(range: Period, filter: QueryFilter): string {
  return href(
    '/explore',
    exploreSearch({
      ...DEFAULT_EXPLORE_QUERY,
      by: 'service',
      grain: 'day',
      period: rangeToken(range),
      compare: 'none',
      filters: [filter],
    }),
  );
}

// Days around the missing days, so that Explore shows each gap with some days of data next to it.
const GAP_MARGIN_DAYS = 7;

// The missing days of an account in Explore: from a week before the first gap to a week after the last one.
function gapHref(account: AccountCoverage): string {
  const missing = [...account.missing_days].sort();
  const from = addDays(missing[0] ?? account.first_date, -GAP_MARGIN_DAYS);
  const to = addDays(missing.at(-1) ?? account.last_date, GAP_MARGIN_DAYS);
  return exploreHref(
    { from: from < account.first_date ? account.first_date : from, to: to > account.last_date ? account.last_date : to },
    {
      dimension: 'billing_account',
      values: [account.billing_account_id],
      missing: false,
    },
  );
}

// The ranges of consecutive missing days, for example Sep 4 to 6 and Sep 12.
function dayRanges(days: readonly string[]): Period[] {
  const ranges: Period[] = [];
  for (const day of [...days].sort()) {
    const last = ranges.at(-1);
    if (last !== undefined && addDays(last.to, 1) === day) last.to = day;
    else ranges.push({ from: day, to: day });
  }
  return ranges;
}

const SHOWN_GAPS = 3;

function missingText(days: readonly string[], format: Formatters, t: Translate): string {
  const ranges = dayRanges(days);
  const shown = ranges.slice(0, SHOWN_GAPS).map((range) =>
    keepTogether(
      range.from === range.to
        ? format.date(range.from)
        : t('data.accountRange', {
            from: format.date(range.from),
            to: format.date(range.to),
          }),
    ),
  );
  const hidden = ranges.slice(SHOWN_GAPS).reduce((sum, range) => sum + dayCount(range), 0);
  if (hidden > 0) shown.push(t('data.moreDays', { count: hidden }));
  return t('data.missingDays', {
    count: days.length,
    days: format.list(shown),
  });
}

function CoverageSection() {
  const t = useT();
  const coverage = useCoverage();
  return (
    <section className="section" aria-labelledby="coverage-heading">
      <h2 id="coverage-heading" className="section-heading">
        {t('data.coverage')}
      </h2>
      {coverage.isPending ? <CoverageSkeleton /> : <QueryStatus query={coverage} />}
      {coverage.data === undefined ? null : <CoverageDetails coverage={coverage.data} />}
    </section>
  );
}

// "August to October 2026: totals only, from AWS cost totals" for the months of a quick start (section 13.5.9).
function totalsText(account: AccountCoverage, format: Formatters, t: Translate): string {
  const months = format.list(monthRanges(account.totals_months).map((range) => monthsText(range, t, format)));
  const name = account.totals_connection ?? '';
  return name === '' ? t('data.totalsOnly', { months }) : t('data.totalsOnlyFrom', { months, name });
}

const SKELETON_ROWS = 3;

// The shape of the coverage while it loads, so that the page does not jump from one line to the full list.
function CoverageSkeleton() {
  const t = useT();
  return (
    <div>
      <p className="sr-only">{t('common.loading')}</p>
      <ul className={styles.accounts} aria-hidden="true">
        {Array.from({ length: SKELETON_ROWS }, (_, index) => (
          <li key={index} className={styles.account}>
            <div className={styles.skeletonText} />
            <div className={styles.skeletonBar} />
            <div className={styles.skeletonText} />
          </li>
        ))}
      </ul>
    </div>
  );
}

function CoverageDetails({ coverage }: { coverage: Coverage }) {
  const t = useT();
  const format = useFormat();
  // Metrics and inventory can come before the bill, so their line shows also with no cost data.
  if (coverage.empty || coverage.first_date === undefined || coverage.data_end_date === undefined) {
    return (
      <>
        <NoData />
        <MetricsLine coverage={coverage} />
      </>
    );
  }
  const range: Period = { from: coverage.first_date, to: coverage.data_end_date };
  // With more than one currency, each account names its currencies, all in the same way.
  const showCurrencies = coverage.currencies.length > 1;
  const accounts = [...coverage.accounts].sort((a, b) => a.billing_account_id.localeCompare(b.billing_account_id));
  return (
    <>
      <ul className={styles.accounts}>
        {accounts.map((account) => (
          <li key={`${account.provider}:${account.billing_account_id}`} className={styles.account}>
            <span className={cx('mono', styles.accountName)} title={account.provider}>
              {account.billing_account_id}
            </span>
            <CoverageBar range={range} account={account} />
            <span className={styles.accountNote}>
              {t('data.accountRange', {
                from: format.date(account.first_date),
                to: format.date(account.last_date),
              })}
              {showCurrencies ? ` · ${account.currencies.join(', ')}` : ''}
              {account.totals_months.length > 0 ? (
                <>
                  <br />
                  {totalsText(account, format, t)}
                </>
              ) : null}
              {account.missing_days.length > 0 ? (
                <>
                  <br />
                  <AppLink href={gapHref(account)} className="up">
                    {missingText(account.missing_days, format, t)}
                  </AppLink>
                </>
              ) : null}
            </span>
          </li>
        ))}
        <li className={styles.account} aria-hidden="true">
          <span />
          <span className={styles.axis}>
            <span>{format.date(range.from)}</span>
            <span>{format.date(range.to)}</span>
          </span>
          <span />
        </li>
      </ul>
      {coverage.currencies.map((currency) => {
        const tag = currency.tag_shares[0];
        const prefix = coverage.currencies.length > 1 ? `${currency.currency}: ` : '';
        return (
          <p key={currency.currency}>
            {prefix}
            <AppLink
              href={exploreHref(range, {
                dimension: 'resource',
                values: [],
                missing: true,
              })}
              className="quiet-link"
            >
              {t('data.resourceShare', {
                percent: format.percent(currency.resource_id_share),
              })}
            </AppLink>
            {tag === undefined ? null : (
              <>
                {' '}
                <AppLink
                  href={exploreHref(range, {
                    dimension: tagDimension(tag.key),
                    values: [],
                    missing: true,
                  })}
                  className="quiet-link"
                >
                  {t('data.tagShare', {
                    percent: format.percent(tag.share),
                    key: tag.key,
                  })}
                </AppLink>
              </>
            )}
          </p>
        );
      })}
      {coverage.time_zones.length > 1 ? (
        <p>{t('data.timeZones', { count: coverage.time_zones.length, zones: format.list(coverage.time_zones) })}</p>
      ) : null}
      {coverage.purchases_not_spread ? <p className="small-note">{t('data.purchasesNotSpread')}</p> : null}
      <MetricsLine coverage={coverage} />
    </>
  );
}

function hasObservations(coverage: Coverage): boolean {
  const { metrics, inventory } = coverage.metrics;
  return metrics.linked + metrics.unlinked + inventory.linked + inventory.unlinked > 0;
}

// "Metrics: 8 resources have a link, 105 do not." One part for each kind that has resources.
function matchingText(coverage: Coverage, t: Translate): string {
  const parts: string[] = [];
  for (const kind of ['metrics', 'inventory'] as const) {
    const { linked, unlinked } = coverage.metrics[kind];
    if (linked + unlinked === 0) continue;
    let text = t('data.someLinked', { linked, unlinked });
    if (unlinked === 0) text = t('data.allLinked', { count: linked });
    if (linked === 0) text = t('data.noneLinked', { count: unlinked });
    parts.push(t('data.kindPart', { kind, text }));
  }
  return parts.join(' ');
}

// The UTC date of an instant, the same day rule as the dates of a metrics or inventory import (section 5.1.8).
function utcDate(instant: string): string {
  return instant.slice(0, 10);
}

// "Metrics: 8 resources, Aug 2 to Oct 10, 2026. Inventory: 4 resources, observed Oct 3, 2026." (section 13.5.9).
// The counts are the same resources that the Resource matching section counts.
function MetricsLine({ coverage }: { coverage: Coverage }) {
  const t = useT();
  const format = useFormat();
  const { metrics, inventory, first_sample: first, last_sample: last, newest_observation: observed } = coverage.metrics;
  const metricResources = metrics.linked + metrics.unlinked;
  const inventoryResources = inventory.linked + inventory.unlinked;
  if (metricResources === 0 && inventoryResources === 0) {
    return (
      <p>
        {t('data.noMetrics')} <AppLink href="/import">{t('data.importFile')}</AppLink>
      </p>
    );
  }
  const parts: string[] = [];
  if (metricResources > 0) {
    parts.push(
      first === undefined || last === undefined
        ? t('data.metricsNoDates', { count: metricResources })
        : t('data.metrics', { count: metricResources, period: format.period({ from: utcDate(first), to: utcDate(last) }) }),
    );
  }
  if (inventoryResources > 0) {
    parts.push(
      observed === undefined
        ? t('data.inventoryNoDate', { count: inventoryResources })
        : t('data.inventory', { count: inventoryResources, date: format.dateWithYear(utcDate(observed)) }),
    );
  }
  return <p>{parts.join(' ')}</p>;
}

// A workspace with no cost data offers the ways to add data, like Findings and Reports do.
function NoData() {
  const t = useT();
  return (
    <div className={styles.emptyState}>
      <p>{t('data.noData')}</p>
      <p className={styles.emptyActions}>
        <AppLink href="/import">{t('data.noData.import')}</AppLink>
        <AppLink href="/">{t('data.noData.sample')}</AppLink>
      </p>
    </div>
  );
}

function rowsOf(item: ImportSummary): number {
  return item.state === 'committed' ? item.record_count : item.rows_new;
}

function countText(item: ImportSummary, count: number, format: Formatters): string {
  return WITHOUT_RECORDS.includes(item.state) ? '–' : format.count(count);
}

// An unfinished import has written nothing, so its deletion is a cancel and needs no confirmation (section 13.5.9).
function useDeleteUnfinished(): { remove: (item: ImportSummary) => Promise<void>; error: unknown } {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [error, setError] = useState<unknown>(null);
  const remove = async (item: ImportSummary) => {
    setError(null);
    try {
      client.setQueryData(keys.import(item.id), await api.cancelImport(item.id));
      await client.invalidateQueries({ queryKey: keys.imports });
      announce(t('delete.done', { name: item.source_name }));
    } catch (failure) {
      setError(failure);
    }
  };
  return { remove, error };
}

function ImportsSection() {
  const t = useT();
  const imports = useImports();
  const deletion = useDeleteUnfinished();
  // The imports of connections are on the page of each connection, so an hourly fetch does not fill this table.
  const all = imports.data?.imports ?? [];
  const list = all.filter((item) => item.connection_id === undefined);
  // Cancelled, failed, and deleted imports wrote nothing that counts, so they wait under "Earlier attempts".
  const current = list.filter((item) => !WITHOUT_RECORDS.includes(item.state));
  const earlier = list.filter((item) => WITHOUT_RECORDS.includes(item.state));
  return (
    <section className="section" aria-labelledby="imports-heading">
      <h2 id="imports-heading" className="section-heading">
        {t('data.imports')}
      </h2>
      <QueryStatus query={imports} />
      {deletion.error === null ? null : <ProblemNote error={deletion.error} />}
      {/* With earlier attempts, the closed list below is the content, so "No imports yet." would be wrong. */}
      {imports.data !== undefined && list.length === 0 ? <p>{t('data.noImports')}</p> : null}
      {current.length === 0 ? null : <ImportTable items={current} onDelete={(item) => void deletion.remove(item)} />}
      {earlier.length === 0 ? null : (
        <details className={styles.earlier}>
          <summary>{t('data.earlierAttempts', { count: earlier.length })}</summary>
          <p className="small-note">{t('data.earlierAttemptsHelp')}</p>
          <ImportTable items={earlier} onDelete={(item) => void deletion.remove(item)} />
        </details>
      )}
      {all.length > list.length ? <p className="small-note">{t('connections.importsLine')}</p> : null}
    </section>
  );
}

function ImportTable({ items, onDelete }: { items: ImportSummary[]; onDelete: (item: ImportSummary) => void }) {
  const t = useT();
  const format = useFormat();
  return (
    <TableFrame label={t('table.imports')}>
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{t('data.table.file')}</th>
            <th scope="col">{t('data.table.type')}</th>
            <th scope="col">{t('data.table.imported')}</th>
            <th scope="col">{t('data.table.period')}</th>
            <th scope="col" className="number">
              {t('data.table.rows')}
            </th>
            <th scope="col" className="number">
              {t('data.table.skipped')}
            </th>
            <th scope="col">{t('data.table.problems')}</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <th scope="row" className={styles.fileCell}>
                <AppLink href={`/data/imports/${encodeURIComponent(item.id)}`} className="mono quiet-link" data-nav-row="">
                  {item.source_name}
                </AppLink>
                {/* An import whose records later imports replaced in full has no active records, so it says "Replaced". */}
                {item.state === 'committed' && !item.replaced ? null : (
                  <span className="small-note"> {t(item.replaced ? 'import.state.replaced' : IMPORT_STATE_LABELS[item.state])}</span>
                )}
                <ReplacedNote item={item} />
                {UNFINISHED.includes(item.state) ? (
                  <span className={styles.rowActions}>
                    <AppLink href={href('/import', { id: item.id })} className="button">
                      {t('importDetail.continue')}
                    </AppLink>
                    <button
                      type="button"
                      className="button"
                      onClick={() => {
                        onDelete(item);
                      }}
                    >
                      {t('importDetail.delete')}
                    </button>
                  </span>
                ) : null}
              </th>
              <td data-label={t('data.table.type')}>{t('mapping.kind.value', { kind: item.kind })}</td>
              {item.state === 'committed' || item.state === 'deleted' ? (
                <td data-label={t('data.table.imported')}>{format.instantDate(item.created_at)}</td>
              ) : (
                // The card has the label "Started", so it shows only the date. The table has the column "Imported".
                <td data-label={t('importDetail.started')}>
                  <span className={styles.tableOnly}>{t('data.started', { date: format.instantDate(item.created_at) })}</span>
                  <span className={styles.cardOnly}>{format.instantDate(item.created_at)}</span>
                </td>
              )}
              <td data-label={t('data.table.period')}>
                {item.charge_period === undefined || WITHOUT_RECORDS.includes(item.state) ? '–' : format.period(item.charge_period)}
              </td>
              <td className="number" data-label={t('data.table.rows')}>
                {countText(item, rowsOf(item), format)}
              </td>
              <td className="number" data-label={t('data.table.skipped')}>
                {countText(item, item.rows_skipped ?? 0, format)}
              </td>
              <td data-label={t('data.table.problems')}>
                {item.rows_rejected > 0 ? t('data.rejected', { count: item.rows_rejected }) : '–'}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

// "152 rows replaced by billing-sep-restated.csv." A later import took the place of these rows, so they no longer count.
function ReplacedNote({ item }: { item: ImportSummary }) {
  const t = useT();
  const format = useFormat();
  const replacements = item.replaced_by ?? [];
  if (item.state !== 'committed' || replacements.length === 0) return null;
  const count = replacements.reduce((sum, replacement) => sum + replacement.records, 0);
  return (
    <span className={cx('small-note', styles.replacedNote)}>
      {t('data.replacedBy', {
        count,
        names: format.list(replacements.map((replacement) => replacement.source_name)),
      })}
    </span>
  );
}

// How many metric and inventory resources have a link to the bill, with the way to the Resource matching screen.
// With no cost data, nothing can have a link yet, so the section says to import a bill first.
function MatchingSection({ coverage }: { coverage: Coverage }) {
  const t = useT();
  return (
    <section className="section" aria-labelledby="matching-heading">
      <div className="section-header">
        <h2 id="matching-heading" className="section-heading">
          {t('data.matching')}
        </h2>
        {coverage.empty ? null : <AppLink href="/data/resources">{t('flow.matchResources')}</AppLink>}
      </div>
      <p>
        {matchingText(coverage, t)}
        {coverage.empty ? ` ${t('data.linkAfterBilling')}` : null}
      </p>
    </section>
  );
}

function ProfilesSection() {
  const t = useT();
  const format = useFormat();
  const mappings = useMappings();
  const names = (mappings.data?.profiles ?? []).map((profile) =>
    profile.built_in
      ? t('data.builtIn', { name: profile.name })
      : profile.plugin === undefined
        ? profile.name
        : t('data.fromPlugin', { name: profile.name, plugin: profile.plugin }),
  );
  return (
    <section className="section" aria-labelledby="profiles-heading">
      <h2 id="profiles-heading" className="section-heading">
        {t('data.profiles')}
      </h2>
      <QueryStatus query={mappings} />
      {mappings.data === undefined ? null : <p>{names.length === 0 ? t('data.noProfiles') : format.list(names, 'unit')}</p>}
    </section>
  );
}

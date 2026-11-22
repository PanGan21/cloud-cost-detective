import { Fragment, useId, useRef, useState } from 'react';
import { useFindings, useLatestAnalysisRun, useNewAnalysisRuns, useRules, useSuppressions, useWorkspace } from '../../api/queries.ts';
import type { FindingList, FindingSummary, SavingsTotal, Suppression } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { href, useGo, useRawSearch } from '../../state/url.ts';
import { useDeleteSuppression, type SuppressionDeletion } from '../../state/useDeleteSuppression.ts';
import { useStartAnalysis } from '../../state/useStartAnalysis.ts';
import { Menu } from '../explore/Menu.tsx';
import { endSentence, eventText, FINDING_TABS, findingHref, hiddenText, reasonText, ruleIsOff } from './findingText.ts';
import { EndedNote, ImpactText, RuleOffNote, SuppressionNote, SuppressionUndo } from './FindingParts.tsx';
import styles from './Findings.module.css';
import {
  CONFIDENCE_FILTERS,
  FINDING_TYPES,
  hasFilters,
  listSearch,
  parseListState,
  toFindingsQuery,
  type FindingsListState,
} from './listQuery.ts';
import { RulesNotRun } from './RulesNotRun.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';

const PAGE_SIZE = 100;
const MAX_LIMIT = 500;

const CONFIDENCE_FILTER_LABELS: Record<(typeof CONFIDENCE_FILTERS)[number], MessageId> = {
  medium: 'findings.confidence.medium',
  high: 'findings.confidence.high',
};

// The Findings list answers "What should we investigate or change next?" (section 13.5.5).
export function FindingsScreen() {
  const t = useT();
  const state = parseListState(useRawSearch());
  const listKey = JSON.stringify(listSearch(state));
  // A new list or filter starts again with the first page. The page stays, so focus and the shown rows stay too.
  const [paging, setPaging] = useState({ listKey, limit: PAGE_SIZE });
  const limit = paging.listKey === listKey ? paging.limit : PAGE_SIZE;
  const list = useFindings(toFindingsQuery(state, limit));
  useNewAnalysisRuns();
  const data = list.data;
  const page = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const focusAfterChange = useFocusAfterChange(data);
  // The row at the index takes focus when a new list removed the control that had it. With no such row, the heading does.
  const rowAt = (index: number) => () => page.current?.querySelectorAll<HTMLElement>('[data-nav-row]')[index] ?? heading.current;
  const deletion = useDeleteSuppression(() => heading.current);
  // The suppressions give the expiry of the suppression that a dismissal made.
  const suppressions = useSuppressions().data?.suppressions;
  const madeBy = new Map((suppressions ?? []).map((item) => [item.id, item]));
  const workspace = useWorkspace();
  // With no optimization findings in the workspace, the line shows only the open count (section 13.5.5).
  // Potential savings never show next to a list of cost increases only (section 5.4.4).
  const hasSavings = data?.has_savings === true;
  const showsSavings = hasSavings && state.type !== 'increase';
  const totals = showsSavings ? data.savings_totals : [];
  // The list shows one currency, so the line under the title gives its total. Else each table gives the total of its currency.
  const oneCurrency = state.currency !== undefined || (data?.currencies.length ?? 0) <= 1;
  // A workspace with no cost data has nothing to analyze, so the list, its tabs, and its filters do not show.
  // Until the page knows the workspace, it shows only its title, so no list shows first and then disappears.
  if (workspace.data?.empty === true) return <NoData />;
  if (workspace.isPending) {
    return (
      <div className="page">
        <h1 className="screen-title">{t('findings.title')}</h1>
      </div>
    );
  }
  return (
    <div ref={page} className="page">
      <div className={styles.header}>
        <h1 ref={heading} className="screen-title" tabIndex={-1}>
          {t('findings.title')}
        </h1>
        <div className={styles.summaryLine}>
          {/* A space while the counts load gives the line its text baseline, so the tabs below do not move. */}
          {/* The place of the savings text stays when a filter hides it, so the tabs below do not move. */}
          <p className={cx(styles.summary, hasSavings && oneCurrency && styles.savingsSummary)}>
            {data === undefined
              ? '\u00a0'
              : state.currency === undefined
                ? t('findings.summary', { count: data.counts.open })
                : t('findings.summaryCurrency', { count: data.counts.open, currency: state.currency })}
            {oneCurrency && totals[0] !== undefined ? (
              <>
                {' '}
                <SavingsTotalLine total={totals[0]} />
              </>
            ) : null}
          </p>
          {/* A popover, so the tabs and the list below stay in place when it opens. */}
          <span className={cx(styles.rank, data === undefined && styles.rankPending)}>
            <Menu label={t('findings.howWeRank')}>
              <div className={styles.rankText}>
                <p>{t('findings.rankText')}</p>
                <p className="small-note">{t('findings.rankFormula')}</p>
                <p className="small-note">{t('findings.rankCurrency')}</p>
              </div>
            </Menu>
          </span>
        </div>
      </div>
      <ListTabs state={state} counts={data?.counts} />
      <ListFilters state={state} currencies={data?.currencies ?? []} />
      {data === undefined ? (
        <QueryStatus query={list} />
      ) : (
        <>
          {list.isError ? <ProblemNote error={list.error} /> : null}
          {data.findings.length === 0 ? (
            <EmptyList
              state={state}
              onRun={() => {
                focusAfterChange(rowAt(0));
              }}
            />
          ) : (
            <FindingsTables
              findings={data.findings}
              // With more than one currency, each table of the Open list gives the total of its currency.
              totals={state.tab === 'open' && showsSavings && !oneCurrency ? totals : undefined}
              ranked={state.tab === 'open'}
              madeBy={madeBy}
              busy={list.isPlaceholderData}
              deletion={deletion}
            />
          )}
          {deletion.error === null ? null : <ProblemNote error={deletion.error} />}
          <MoreFindings
            list={data}
            canGrow={limit < MAX_LIMIT}
            onMore={() => {
              focusAfterChange(rowAt(data.findings.length));
              setPaging({ listKey, limit: Math.min(limit + PAGE_SIZE, MAX_LIMIT) });
            }}
          />
        </>
      )}
      {/* After the list, so it does not show above the list while it loads and then move down. */}
      {data === undefined ? null : <RulesNotRun />}
      <SuppressionUndo deletion={deletion} />
    </div>
  );
}

function ListTabs({ state, counts }: { state: FindingsListState; counts: FindingList['counts'] | undefined }) {
  const t = useT();
  const format = useFormat();
  return (
    <nav aria-label={t('findings.lists')} className={styles.tabs}>
      {FINDING_TABS.map((tab) => (
        <AppLink
          key={tab}
          href={href('/findings', listSearch({ ...state, tab }))}
          className={styles.tab}
          aria-current={tab === state.tab ? 'page' : undefined}
        >
          {t('findings.tab', { tab })}{' '}
          <span className={styles.tabCount}>{counts === undefined ? '' : format.count(counts[tab])}</span>
        </AppLink>
      ))}
    </nav>
  );
}

function ListFilters({ state, currencies }: { state: FindingsListState; currencies: readonly string[] }) {
  const t = useT();
  const go = useGo();
  const ids = { type: useId(), confidence: useId(), currency: useId() };
  const set = (patch: Partial<FindingsListState>) => {
    go(href('/findings', listSearch({ ...state, ...patch })));
  };
  const currencyOptions = state.currency === undefined || currencies.includes(state.currency) ? currencies : [state.currency, ...currencies];
  return (
    <div className={styles.filters} role="group" aria-label={t('findings.filters')}>
      <div className={styles.filter}>
        <label htmlFor={ids.type}>{t('findings.type')}</label>
        <select
          id={ids.type}
          className="select"
          value={state.type ?? ''}
          onChange={(event) => {
            set({ type: FINDING_TYPES.find((type) => type === event.target.value) });
          }}
        >
          <option value="">{t('findings.type.all')}</option>
          {FINDING_TYPES.map((type) => (
            <option key={type} value={type}>
              {t('findings.type.value', { type })}
            </option>
          ))}
        </select>
      </div>
      <div className={styles.filter}>
        <label htmlFor={ids.confidence}>{t('findings.confidence')}</label>
        <select
          id={ids.confidence}
          className="select"
          value={state.confidence ?? ''}
          onChange={(event) => {
            set({ confidence: CONFIDENCE_FILTERS.find((level) => level === event.target.value) });
          }}
        >
          <option value="">{t('findings.confidence.any')}</option>
          {CONFIDENCE_FILTERS.map((level) => (
            <option key={level} value={level}>
              {t(CONFIDENCE_FILTER_LABELS[level])}
            </option>
          ))}
        </select>
      </div>
      <div className={styles.filter}>
        <label htmlFor={ids.currency}>{t('findings.currency')}</label>
        <select
          id={ids.currency}
          className={cx('select', styles.currencySelect)}
          value={state.currency ?? ''}
          onChange={(event) => {
            set({ currency: event.target.value === '' ? undefined : event.target.value });
          }}
        >
          <option value="">{t('findings.currency.all')}</option>
          {currencyOptions.map((currency) => (
            <option key={currency} value={currency}>
              {currency}
            </option>
          ))}
        </select>
      </div>
    </div>
  );
}

// The API sorts by currency, the main currency first, then by priority. Ranks restart in each currency, because impacts in different currencies do not compare.
function currencyGroups(findings: readonly FindingSummary[]): { currency: string; findings: FindingSummary[] }[] {
  const groups: { currency: string; findings: FindingSummary[] }[] = [];
  for (const finding of findings) {
    const last = groups[groups.length - 1];
    if (last?.currency === finding.impact.currency) {
      last.findings.push(finding);
    } else {
      groups.push({ currency: finding.impact.currency, findings: [finding] });
    }
  }
  return groups;
}

// While a new tab or filter loads, the old rows stay in place, dimmed and marked busy.
// The priority rank applies only to open findings, so only the Open list shows it.
interface FindingsTablesProps {
  findings: readonly FindingSummary[];
  // The savings totals for a line in the caption of each table, or undefined for a list with no such lines.
  totals: readonly SavingsTotal[] | undefined;
  ranked: boolean;
  // The active suppressions by their ID.
  madeBy: ReadonlyMap<string, Suppression>;
  busy: boolean;
  deletion: SuppressionDeletion;
}

function FindingsTables({ findings, totals, ranked, madeBy, busy, deletion }: FindingsTablesProps) {
  const t = useT();
  const groups = currencyGroups(findings);
  const offRules = new Map((useRules().data?.rules ?? []).flatMap((rule) => (ruleIsOff(rule) ? [[rule.id, rule.name]] : [])));
  return (
    <div className={cx(styles.groups, busy && styles.busy)} aria-busy={busy}>
      {groups.map((group) => (
        <Fragment key={group.currency}>
          <TableFrame label={t('findings.group', { currency: group.currency })}>
            <table className={cx('ledger stack-table', styles.table)}>
              {/* The total of a currency is part of the caption of its table, so it reads with that table. */}
              <caption className={groups.length > 1 || totals !== undefined ? styles.caption : 'sr-only'}>
                {t('findings.group', { currency: group.currency })}
                {totals === undefined ? null : <GroupTotal total={totals.find((total) => total.currency === group.currency)} />}
              </caption>
              <thead>
                <tr>
                  {ranked ? (
                    <th scope="col" className={cx('number', styles.rankCell)}>
                      {t('findings.column.rank')}
                    </th>
                  ) : null}
                  <th scope="col">{t('findings.column.finding')}</th>
                  <th scope="col" className={cx('number', styles.impactCell)}>
                    {t('findings.column.impact')}
                  </th>
                  <th scope="col" className={styles.wordCell}>
                    {t('findings.column.confidence')}
                  </th>
                  <th scope="col" className={styles.wordCell}>
                    {t('findings.column.risk')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {group.findings.map((finding, index) => (
                  <FindingRow
                    key={finding.key}
                    finding={finding}
                    ruleOff={offRules.get(finding.rule_id)}
                    rank={ranked ? index + 1 : undefined}
                    made={finding.review?.suppression_id === undefined ? undefined : madeBy.get(finding.review.suppression_id)}
                    deletion={deletion}
                  />
                ))}
              </tbody>
            </table>
          </TableFrame>
        </Fragment>
      ))}
    </div>
  );
}

// "Potential savings: 430.00–780.00 USD a month. 3 findings are not estimated." (section 5.5).
// Node findings and Kubernetes workload findings can count the same money, so the line then says so.
function SavingsTotalLine({ total }: { total: SavingsTotal }) {
  const t = useT();
  const format = useFormat();
  const parts = total.findings_counted > 0 ? [t('findings.savingsTotal', { range: format.moneyRange(total.low, total.high) })] : [];
  if (total.overlap) parts.push(t('findings.overlap'));
  if (total.not_estimated > 0) parts.push(t('findings.notEstimated', { count: total.not_estimated }));
  return <>{parts.join(' ')}</>;
}

// The line keeps its place when a filter hides the total, so the table below does not move.
function GroupTotal({ total }: { total: SavingsTotal | undefined }) {
  const t = useT();
  return <span className={styles.groupTotal}>{total === undefined ? t('findings.noSavings') : <SavingsTotalLine total={total} />}</span>;
}

interface FindingRowProps {
  finding: FindingSummary;
  // The name of the rule of the finding when the rule is disabled.
  ruleOff: string | undefined;
  rank: number | undefined;
  made: Suppression | undefined;
  deletion: SuppressionDeletion;
}

function FindingRow({ finding, ruleOff, rank, made, deletion }: FindingRowProps) {
  const t = useT();
  const format = useFormat();
  // A continuous finding has no event days, so its date line says when the tool first found it.
  const event = eventText(finding, format) ?? t('findings.firstFound', { date: format.instantDate(finding.first_seen_at) });
  const reason = finding.status === 'dismissed' && finding.review !== undefined ? reasonText(finding.review, t) : undefined;
  return (
    <tr>
      {rank === undefined ? null : (
        <td className={cx('number', styles.rankCell)} data-label={t('findings.column.rank')}>
          {format.count(rank)}
        </td>
      )}
      <th scope="row" className={styles.findingCell}>
        <AppLink href={findingHref(finding.key)} className={cx('quiet-link', styles.title)} data-nav-row>
          <bdi>{format.serverText(finding.title)}</bdi>
        </AppLink>
        <span className={styles.secondary}>{event}</span>
        <EndedNote finding={finding} />
        {reason === undefined ? null : (
          <span className={styles.secondary}>
            {endSentence(t('findings.dismissedReason', { reason }))}
            {made === undefined ? null : (
              <>
                {` ${hiddenText(made, t, format)} `}
                <AppLink href="/settings#suppressions">{t('findings.manageSuppression')}</AppLink>
              </>
            )}
          </span>
        )}
        {ruleOff === undefined ? null : <RuleOffNote ruleId={finding.rule_id} name={ruleOff} />}
        {finding.suppression === undefined ? null : <SuppressionNote suppression={finding.suppression} deletion={deletion} />}
      </th>
      <td className={cx('number', styles.impactCell)} data-label={t('findings.column.impact')}>
        <span className={styles.impact}>
          <ImpactText finding={finding} stacked mono />
        </span>
      </td>
      <td data-label={t('findings.column.confidence')}>{t('confidence.word', { value: finding.confidence })}</td>
      <td data-label={t('findings.column.risk')}>{t('risk.word', { value: finding.risk })}</td>
    </tr>
  );
}

function MoreFindings({ list, canGrow, onMore }: { list: FindingList; canGrow: boolean; onMore: () => void }) {
  const t = useT();
  if (list.total <= list.findings.length) return null;
  return (
    <div className="actions">
      <p className="small-note">{t('findings.shown', { shown: list.findings.length, total: list.total })}</p>
      {canGrow ? (
        <button type="button" className="button" onClick={onMore}>
          {t('findings.showMore')}
        </button>
      ) : null}
    </div>
  );
}

function EmptyList({ state, onRun }: { state: FindingsListState; onRun: () => void }) {
  const t = useT();
  if (hasFilters(state)) return <p className={styles.empty}>{t('findings.empty.filtered')}</p>;
  if (state.tab !== 'open') {
    return (
      <div className={styles.emptyState}>
        <p>{t('findings.empty.tab', { tab: state.tab })}</p>
        <div>
          <AppLink href={href('/findings', listSearch({ ...state, tab: 'open' }))}>{t('findings.seeOpen')}</AppLink>
        </div>
      </div>
    );
  }
  return <NoOpenFindings onRun={onRun} />;
}

// The empty Open list says when the analysis last ran, and offers to run it again.
// New findings remove this button, so `onRun` lets the screen move focus.
function NoOpenFindings({ onRun }: { onRun: () => void }) {
  const t = useT();
  const format = useFormat();
  const run = useLatestAnalysisRun();
  const analysis = useStartAnalysis();
  const latest = run.data;
  let text = t('findings.noRun');
  if (analysis.running) {
    text = t('findings.running');
  } else if (latest !== undefined) {
    text = t('findings.lastRun', { when: format.instant(latest.finished_at ?? latest.started_at), days: latest.coverage.data_days });
  }
  return (
    <div className={styles.emptyState}>
      <p>
        {t('findings.empty.open')} {run.isPending ? '' : text}
      </p>
      {run.isError ? <ProblemNote error={run.error} /> : null}
      <div>
        <button
          type="button"
          className="button button-primary"
          onClick={() => {
            onRun();
            void analysis.start();
          }}
          aria-disabled={analysis.running}
        >
          {latest === undefined ? t('findings.run') : t('findings.runAgain')}
        </button>
      </div>
      {analysis.error === null ? null : <ProblemNote error={analysis.error} />}
    </div>
  );
}

// A workspace with no cost data: the analysis has nothing to read, so the screen offers the ways to add data.
function NoData() {
  const t = useT();
  return (
    <div className="page">
      <h1 className="screen-title">{t('findings.title')}</h1>
      <div className={styles.emptyState}>
        <p>{t('findings.noData')}</p>
        <p className={styles.emptyActions}>
          <AppLink href="/import">{t('findings.noData.import')}</AppLink>
          <AppLink href="/">{t('findings.noData.sample')}</AppLink>
        </p>
      </div>
    </div>
  );
}

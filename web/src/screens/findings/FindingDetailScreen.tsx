import { useQueryClient } from '@tanstack/react-query';
import { Fragment, useRef, useState, type Ref } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useFinding, useNewAnalysisRuns, usePlugins, useRules, useSuppressions } from '../../api/queries.ts';
import type { EvidenceItem, FindingDetail, ObservedValue, Plugin, ReviewEvent, ReviewRequest, Rule, Suppression } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { useScreenTitle } from '../../components/AppShellPage.ts';
import { cx } from '../../components/cx.ts';
import { EvidenceMark } from '../../components/EvidenceMark.tsx';
import { isPlainClick } from '../../components/plainClick.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { withUnit } from '../../format/number.ts';
import { useFormat } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { useAskOverlay } from '../../state/ask.ts';
import { encodeRecordsTarget } from '../../state/records.ts';
import { useDeleteSuppression } from '../../state/useDeleteSuppression.ts';
import { useOverlayParam, usePathname } from '../../state/url.ts';
import { DismissMenu } from './DismissMenu.tsx';
import { evidenceTarget, noCostDays, samplesTarget } from './evidence.ts';
import { FindingChart } from './FindingChart.tsx';
import styles from './FindingDetail.module.css';
import { FindingHistory } from './FindingHistory.tsx';
import { MeasuredLine, SavingsSection } from './SavingsSection.tsx';
import { ImpactText, PluginRemovedNote, RuleOffNote, SuppressionNote, SuppressionUndo } from './FindingParts.tsx';
import { endSentence, hiddenText, latestReview, reasonText, repeatRequest, ruleIsOff, scopeText } from './findingText.ts';

const DETAIL_PATH = /^\/findings\/([^/]+)$/;
// A cost for each unit has a unit such as "USD per hour".
const RATE_UNIT = /^([A-Z]{3}) per /;
const NEW_COST_RULE = 'anomaly.new_cost';
const PLUGIN_RULE_PREFIX = 'custom.';
const YAML_RULE_METHOD = 'Custom rule from the plugin ';

export function FindingDetailScreen() {
  const t = useT();
  const match = DETAIL_PATH.exec(usePathname());
  const key = match?.[1] === undefined ? undefined : decodeURIComponent(match[1]);
  const finding = useFinding(key);
  useNewAnalysisRuns();
  if (finding.error instanceof ApiError && finding.error.status === 404) return <FindingNotFound />;
  return (
    <div className="page">
      <AppLink href="/findings">{t('finding.back')}</AppLink>
      <QueryStatus query={finding} />
      {finding.data === undefined ? null : <FindingView finding={finding.data} />}
    </div>
  );
}

// A link to a finding that a later analysis replaced, or a wrong address, gets a page that says so (section 13.6, rule 3).
function FindingNotFound() {
  const t = useT();
  return (
    <div className="page">
      <h1 className="screen-title">{t('finding.notFound')}</h1>
      <p>{t('finding.notFoundText')}</p>
      <p>
        <AppLink href="/findings">{t('finding.notFoundAction')}</AppLink>
      </p>
    </div>
  );
}

// The undo of a review action undoes its event. The undo of "Reopen" sends the review action again.
interface Undo {
  id: string;
  message: string;
  redo?: ReviewRequest;
}

// Another window changed the finding first: the action is no longer possible, or the review is already undone.
function changedElsewhere(failure: unknown): boolean {
  return failure instanceof ApiError && (failure.status === 409 || failure.status === 404);
}

// A main column with the explanation and a margin column with the review actions (section 13.5.6).
function FindingView({ finding }: { finding: FindingDetail }) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [undo, setUndo] = useState<Undo | null>(null);
  const [changed, setChanged] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const actions = useRef<HTMLDivElement>(null);
  const focusAfterChange = useFocusAfterChange(finding);
  const focusAfterTimeout = useFocusAfterChange(undo);
  // An undo, a deleted suppression, or the end of the undo message removes the control that had focus.
  const reviewStart = () => actions.current?.querySelector<HTMLElement>('button, summary') ?? heading.current;
  // One undo message at a time: a delete ends the message of a review, and a review ends the message of a delete.
  const deletion = useDeleteSuppression(reviewStart, () => {
    setUndo(null);
  });
  const suppressions = useSuppressions().data?.suppressions ?? [];
  const rules = useRules();
  const plugins = usePlugins();
  const rule = rules.data?.rules.find((item) => item.id === finding.rule_id);
  const removedPlugin = removedPluginOf(finding, rules.data?.rules, plugins.data?.plugins);
  useScreenTitle(format.serverText(finding.title));

  const afterChange = (next: FindingDetail) => {
    client.setQueryData(keys.finding(finding.key), next);
    void client.invalidateQueries({ queryKey: keys.findingLists });
    void client.invalidateQueries({ queryKey: keys.suppressions });
  };

  // The page shows the finding as it is now, and says that it changed. A finding that no longer exists gets its own page.
  const fail = async (failure: unknown) => {
    if (!changedElsewhere(failure)) {
      setError(failure);
      return;
    }
    setUndo(null);
    focusAfterChange(reviewStart);
    await Promise.all([
      client.invalidateQueries({ queryKey: keys.finding(finding.key) }),
      client.invalidateQueries({ queryKey: keys.findingLists }),
      client.invalidateQueries({ queryKey: keys.suppressions }),
    ]);
    setChanged(true);
    // The note mounts with its text, which a live region does not read, so the announcer says it too.
    const now = client.getQueryData<FindingDetail>(keys.finding(finding.key));
    if (now !== undefined) announce(t('finding.changedElsewhere', { status: now.status }));
  };

  const review = async (request: ReviewRequest) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    setChanged(false);
    try {
      const result = await api.reviewFinding(finding.key, request);
      afterChange(result.finding);
      if (deletion.deleted !== null) deletion.end();
      setUndo({
        id: result.event.id,
        message: t('finding.done', { action: request.action }),
      });
    } catch (failure) {
      await fail(failure);
    } finally {
      setBusy(false);
    }
  };

  const undoReview = async (eventId: string) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    setChanged(false);
    try {
      const restored = await api.undoReview(finding.key, eventId);
      focusAfterChange(reviewStart);
      setUndo(null);
      afterChange(restored);
      announce(t('finding.undone'));
    } catch (failure) {
      await fail(failure);
    } finally {
      setBusy(false);
    }
  };

  // "Reopen" undoes the latest review, and its own undo sends that review again with the same reason, note, and suppression.
  // The message says the status after the reopen, because the finding can return to acknowledged instead of open.
  const reopen = async (event: ReviewEvent) => {
    if (busy) return;
    const suppression = suppressions.find((item) => item.id === event.suppression_id);
    setBusy(true);
    setError(null);
    setChanged(false);
    try {
      const restored = await api.undoReview(finding.key, event.id);
      afterChange(restored);
      if (deletion.deleted !== null) deletion.end();
      const reopened = t('finding.reopened', { status: restored.status });
      setUndo({
        id: `reopen-${event.id}`,
        message: suppression === undefined ? reopened : `${reopened} ${t('finding.reopenedShown')}`,
        redo: repeatRequest(event, suppression),
      });
    } catch (failure) {
      await fail(failure);
    } finally {
      setBusy(false);
    }
  };

  const latest = latestReview(finding.history);
  return (
    <>
      <div className={styles.layout}>
        <header className={styles.head}>
          <h1 ref={heading} className="screen-title" tabIndex={-1}>
            <bdi>{format.serverText(finding.title)}</bdi>
          </h1>
          <p className={styles.meta}>
            {t('finding.subtitle', {
              rule: finding.rule_name,
              date: format.instantDate(finding.first_seen_at),
            })}
            {finding.detection_state === 'no_longer_detected' && finding.no_longer_detected_at !== undefined
              ? ` ${finding.ended_by_limits === true ? t('finding.endedByLimits') : t('finding.notDetected', { date: format.instantDate(finding.no_longer_detected_at) })}`
              : ''}
          </p>
          {/* The review status has a line of its own, so a review does not wrap the line above and move the actions. */}
          <p className={styles.meta}>{statusText(finding, latest, t, format.instantDate)}</p>
          <p className={styles.meta}>
            <Msg id="finding.scope" values={{ scope: <bdi>{scopeText(finding.scope, t, format)}</bdi> }} />
          </p>
          {rule === undefined || !ruleIsOff(rule) ? null : <RuleOffNote ruleId={rule.id} name={rule.name} />}
          {removedPlugin === undefined ? null : <PluginRemovedNote name={removedPlugin} />}
        </header>

        <aside className={styles.margin} aria-label={t('finding.actions')}>
          <ReviewActions
            ref={actions}
            finding={finding}
            latest={latest}
            suppressions={suppressions}
            busy={busy}
            onReview={(request) => void review(request)}
            onReopen={(event) => void reopen(event)}
          />
          {finding.suppression === undefined ? null : <SuppressionNote suppression={finding.suppression} deletion={deletion} />}
          {changed ? <p className="small-note">{t('finding.changedElsewhere', { status: finding.status })}</p> : null}
          {error === null ? null : <ProblemNote error={error} />}
          {deletion.error === null ? null : <ProblemNote error={deletion.error} />}
        </aside>

        <div className={styles.main}>
          <section className={styles.section} aria-labelledby="finding-saw">
            <h2 id="finding-saw" className="section-heading">
              {t('finding.whatWeSaw')}
            </h2>
            <p className="text-block">{format.serverText(finding.observation.summary)}</p>
            <FindingChart finding={finding} />
            <Observation finding={finding} />
          </section>

          <section className={styles.section} aria-labelledby="finding-why">
            <h2 id="finding-why" className="section-heading">
              {t('finding.whyItMatters')}
            </h2>
            <p className="text-block">{format.serverText(finding.why_it_matters)}</p>
          </section>

          {finding.evidence.length === 0 ? null : <Evidence finding={finding} />}

          {finding.savings === undefined ? null : <SavingsSection finding={finding} savings={finding.savings} />}

          {/* "How we estimated this" gives the range of an optimization finding, so its Impact shows only a measurement.
              The measurement belongs to the resolve, so a reopened finding has none (section 5.5). */}
          {finding.type !== 'optimize' ? (
            <section className={styles.section} aria-labelledby="finding-impact">
              <h2 id="finding-impact" className="section-heading">
                {t('finding.impact')}
              </h2>
              <p className={styles.impact}>
                <ImpactText finding={finding} />
              </p>
            </section>
          ) : finding.status === 'resolved' && finding.savings?.measured !== undefined ? (
            <section className={styles.section} aria-labelledby="finding-impact">
              <h2 id="finding-impact" className="section-heading">
                {t('finding.impact')}
              </h2>
              <MeasuredLine measured={finding.savings.measured} />
            </section>
          ) : null}

          <section className={styles.section} aria-labelledby="finding-confidence">
            <h2 id="finding-confidence" className="section-heading">
              {t('finding.confidence', { value: t('confidence.word', { value: finding.confidence }) })}
            </h2>
            <Reasons reasons={finding.confidence_reasons} />
          </section>

          <section className={styles.section} aria-labelledby="finding-risk">
            <h2 id="finding-risk" className="section-heading">
              {t('finding.risk', { value: t('risk.word', { value: finding.risk }) })}
            </h2>
            <Reasons reasons={finding.risk_reasons} />
          </section>

          {finding.missing_data.length === 0 ? null : (
            <section className={styles.section} aria-labelledby="finding-missing">
              <h2 id="finding-missing" className="section-heading">
                {t('finding.missingData')}
              </h2>
              <Reasons reasons={finding.missing_data} />
            </section>
          )}

          <NextSteps finding={finding} />
          <Limits finding={finding} />

          <section className={styles.section} aria-labelledby="finding-history">
            <h2 id="finding-history" className="section-heading">
              {t('finding.history')}
            </h2>
            <FindingHistory
              history={finding.history}
              endedByLimits={finding.ended_by_limits === true}
              suppressions={suppressions}
              busy={busy}
              onUndo={(eventId) => void undoReview(eventId)}
            />
          </section>
        </div>
      </div>
      {undo === null ? null : (
        <UndoMessage
          key={undo.id}
          message={undo.message}
          onUndo={() => void (undo.redo === undefined ? undoReview(undo.id) : review(undo.redo))}
          onTimeout={() => {
            focusAfterTimeout(reviewStart);
            setUndo(null);
          }}
        />
      )}
      <SuppressionUndo deletion={deletion} />
    </>
  );
}

function statusText(finding: FindingDetail, latest: ReviewEvent | undefined, t: Translate, date: (iso: string) => string): string {
  if (finding.status === 'open' || latest === undefined) return t('finding.stateNoDate', { status: finding.status });
  return t('finding.state', { status: finding.status, date: date(latest.at) });
}

interface ReviewActionsProps {
  ref: Ref<HTMLDivElement>;
  finding: FindingDetail;
  latest: ReviewEvent | undefined;
  suppressions: readonly Suppression[];
  busy: boolean;
  onReview: (request: ReviewRequest) => void;
  onReopen: (event: ReviewEvent) => void;
}

// The actions keep their order for every status, so nothing moves after a review. Acknowledge is the one primary
// action of an open finding. A reviewed finding has "Reopen" in that place. "Dismiss" and "Mark resolved" share one
// grid cell with the note of the review, and the cell keeps the height of the choices after they hide. Only a
// dismissal note with more lines than the choices makes the cell taller and moves what is below it by those lines.
function ReviewActions({ ref, finding, latest, suppressions, busy, onReview, onReopen }: ReviewActionsProps) {
  const t = useT();
  const open = finding.status === 'open';
  const reviewable = open || finding.status === 'acknowledged';
  return (
    <div ref={ref} className={styles.actions}>
      {open ? (
        <button
          type="button"
          className="button button-primary"
          aria-disabled={busy}
          onClick={() => {
            onReview({ action: 'acknowledge' });
          }}
        >
          {t('finding.acknowledge')}
        </button>
      ) : null}
      {open || latest === undefined ? null : (
        <button
          type="button"
          className="button"
          aria-disabled={busy}
          onClick={() => {
            onReopen(latest);
          }}
        >
          {t('finding.reopen')}
        </button>
      )}
      <div className={styles.shared}>
        <div className={cx(styles.choices, !reviewable && styles.detailHidden)} aria-hidden={!reviewable} inert={!reviewable}>
          <DismissMenu disabled={busy} onDismiss={onReview} />
          <button
            type="button"
            className="link-button"
            aria-disabled={busy}
            onClick={() => {
              onReview({ action: 'resolve' });
            }}
          >
            {t('finding.resolve')}
          </button>
        </div>
        {open || latest === undefined ? null : <ReviewNote finding={finding} latest={latest} suppressions={suppressions} />}
      </div>
      <AskAboutThis />
    </div>
  );
}

// Opens the Ask panel, which offers the questions about this finding.
function AskAboutThis() {
  const t = useT();
  const ask = useAskOverlay();
  return (
    <button type="button" className="link-button" aria-haspopup="dialog" onClick={ask.open}>
      {t('finding.askAbout')}
    </button>
  );
}

// The line under the title already says the status and its date. So the note says only the reason of a dismissal
// and, for a dismissal that hides future findings, until when.
function ReviewNote({ finding, latest, suppressions }: { finding: FindingDetail; latest: ReviewEvent; suppressions: readonly Suppression[] }) {
  const t = useT();
  const format = useFormat();
  const suppression = suppressions.find((item) => item.id === latest.suppression_id);
  const reason = reasonText(latest, t);
  if (finding.status !== 'dismissed' || reason === undefined) return null;
  return (
    <div className={styles.review}>
      <p>{endSentence(t('finding.reason', { reason }))}</p>
      {suppression === undefined ? null : <p className="small-note">{hiddenText(suppression, t, format)}</p>}
    </div>
  );
}

function ObservedText({ value, signed = false }: { value: ObservedValue; signed?: boolean }) {
  const format = useFormat();
  if (value.money !== undefined) {
    const amount = <Amount money={value.money} signed={signed} tone={signed} />;
    // A unit with money says what the amount is for, as in "1.29 USD a week".
    return value.unit === undefined || value.unit === '' ? amount : <>{amount}{`\u00a0${value.unit}`}</>;
  }
  if (value.number !== undefined) {
    const unit = value.unit ?? '';
    // A size in bytes shows with a decimal unit, for example "5.1 TB".
    if (unit === 'bytes') return <>{format.bytes(value.number)}</>;
    const currency = RATE_UNIT.exec(unit)?.[1];
    return <>{withUnit(currency === undefined ? format.decimal(value.number) : format.rate(value.number, currency), unit)}</>;
  }
  // Tags come as key and value pairs, so a comma or "=" inside a value shows as it is, with no escape characters.
  if (value.tags !== undefined && value.tags.length > 0) return <>{value.tags.map((tag) => `${tag.key}=${tag.value}`).join(', ')}</>;
  return <>{value.text === undefined ? '–' : format.serverText(value.text)}</>;
}

// A plugin rule has the ID custom.<name> and the version <version>+<hash> (section 5.11.4).
function pluginOf(finding: FindingDetail): { name: string; version: string } | undefined {
  if (!finding.rule_id.startsWith(PLUGIN_RULE_PREFIX)) return undefined;
  return { name: finding.rule_id.slice(PLUGIN_RULE_PREFIX.length), version: finding.rule_version.split('+')[0] ?? finding.rule_version };
}

// The plugin of a plugin rule that is in neither the rule list nor the plugin list. An invalid plugin does not load, so
// its rule is not in the rule list, but the plugin list has it.
function removedPluginOf(finding: FindingDetail, rules: readonly Rule[] | undefined, plugins: readonly Plugin[] | undefined): string | undefined {
  const plugin = pluginOf(finding);
  if (plugin === undefined || rules === undefined || plugins === undefined) return undefined;
  if (rules.some((item) => item.id === finding.rule_id) || plugins.some((item) => item.name === plugin.name)) return undefined;
  return plugin.name;
}

// "Rule from the plugin nat_gateway_cost, version 1.0.0". The plugin gives the name and the version.
function PluginRuleText({ plugin }: { plugin: { name: string; version: string } }) {
  return <Msg id="finding.pluginRule" values={{ name: <bdi>{plugin.name}</bdi>, version: <bdi>{plugin.version}</bdi> }} />;
}

function Observation({ finding }: { finding: FindingDetail }) {
  const t = useT();
  const format = useFormat();
  const observation = finding.observation;
  const limit = observation.limit ?? observation.chart_limit;
  const plugin = pluginOf(finding);
  return (
    <dl className={styles.facts}>
      <dt>{t('finding.observed')}</dt>
      <dd>
        <ObservedText value={observation.observed} />
        <span className={styles.factNote}>{format.period(observation.period)}</span>
      </dd>
      {/* Some optimization findings, such as an unattached volume, have no baseline and no difference. */}
      {/* A utilization rule compares with its limit, and its difference says how many points it is from the limit. */}
      {observation.baseline !== undefined || limit === undefined ? null : (
        <>
          <dt>{t('finding.limit')}</dt>
          <dd>
            <ObservedText value={limit} />
          </dd>
        </>
      )}
      {observation.baseline === undefined ? null : (
        <>
          <dt>{t('finding.baseline')}</dt>
          <dd>
            <ObservedText value={observation.baseline} />
            {observation.baseline_period === undefined ? null : <span className={styles.factNote}>{format.period(observation.baseline_period)}</span>}
          </dd>
        </>
      )}
      {observation.difference === undefined ? null : (
        <>
          <dt>{t('finding.difference')}</dt>
          <dd>
            {/* An optimization finding is no cost increase, so its difference shows as the server sends it, with no "+" and no red. */}
            <ObservedText value={observation.difference} signed={finding.type !== 'optimize'} />
            {observation.change_ratio === undefined ? null : ` (${format.percent(observation.change_ratio, true)})`}
          </dd>
        </>
      )}
      <dt>{t('finding.method')}</dt>
      <dd>
        {/* The method of a YAML rule only names its plugin, so the line with the version replaces it (section 5.11.4). */}
        {plugin !== undefined && observation.method === `${YAML_RULE_METHOD}${plugin.name}` ? (
          <PluginRuleText plugin={plugin} />
        ) : (
          <>
            <bdi>{format.serverText(observation.method)}</bdi>
            {plugin === undefined ? null : (
              <span className={styles.factNote}>
                <PluginRuleText plugin={plugin} />
              </span>
            )}
          </>
        )}
      </dd>
    </dl>
  );
}

function Evidence({ finding }: { finding: FindingDetail }) {
  const t = useT();
  return (
    <section className={styles.section} aria-labelledby="finding-evidence">
      <h2 id="finding-evidence" className="section-heading">
        {t('finding.evidence')}
      </h2>
      <ul className={styles.evidence}>
        {finding.evidence.map((item) => (
          <EvidenceRow key={item.id} item={item} finding={finding} />
        ))}
      </ul>
    </section>
  );
}

function EvidenceRow({ item, finding }: { item: EvidenceItem; finding: FindingDetail }) {
  const t = useT();
  const format = useFormat();
  const overlay = useOverlayParam('records');
  const samples = samplesTarget(item, format.serverText(finding.title));
  const target = samples === undefined ? evidenceTarget(item, format.serverText(finding.title), t('records.usedForValue')) : undefined;
  const days = noCostDays(item);
  const emptyText =
    days === undefined
      ? undefined
      : t('finding.noCostDays', {
          days,
          newCost: String(finding.rule_id === NEW_COST_RULE),
        });
  let encoded: string | undefined;
  if (samples !== undefined) encoded = encodeRecordsTarget(samples);
  else if (target !== undefined) encoded = encodeRecordsTarget(emptyText === undefined ? target : { ...target, emptyText });
  // Metric evidence opens its samples, an inventory item its record, and a cost its records.
  const action = samples === undefined ? t('finding.seeRecords') : samples.kind === 'metric_samples' ? t('finding.seeSamples') : t('finding.seeRecord');
  const value = <ObservedText value={item.value} />;
  return (
    <li className={styles.evidenceItem}>
      <span className={styles.evidenceMark}>
        <EvidenceMark
          label={item.id}
          href={encoded === undefined ? undefined : overlay.hrefFor(encoded)}
          title={encoded === undefined ? undefined : `${item.id}: ${action}`}
          onOpen={
            encoded === undefined
              ? undefined
              : () => {
                  overlay.open(encoded);
                }
          }
        />
      </span>
      <span className={styles.evidenceLabel}>{format.serverText(item.label)}</span>
      <span className={styles.evidenceValue}>
        {item.previous === undefined ? value : <Msg id="finding.evidenceChange" values={{ previous: <ObservedText value={item.previous} />, value }} />}
      </span>
      <span className={styles.evidenceAction}>
        {encoded !== undefined ? (
          <a
            href={overlay.hrefFor(encoded)}
            onClick={(event) => {
              if (!isPlainClick(event)) return;
              event.preventDefault();
              overlay.open(encoded);
            }}
          >
            {action}
          </a>
        ) : item.query_ref === undefined ? null : (
          <details className={styles.query}>
            <summary className="link-button">{t('finding.seeQuery')}</summary>
            <p className="mono">{`${item.query_ref.function}(${JSON.stringify(item.query_ref.params)})`}</p>
          </details>
        )}
      </span>
    </li>
  );
}

function Reasons({ reasons }: { reasons: readonly string[] }) {
  const format = useFormat();
  if (reasons.length === 0) return null;
  return (
    <ul className={styles.reasons}>
      {reasons.map((reason) => (
        <li key={reason}>{format.serverText(reason)}</li>
      ))}
    </ul>
  );
}

function NextSteps({ finding }: { finding: FindingDetail }) {
  const t = useT();
  const format = useFormat();
  const steps = finding.next_steps;
  return (
    <section className={styles.section} aria-labelledby="finding-next">
      <h2 id="finding-next" className="section-heading">
        {t('finding.nextSteps')}
      </h2>
      {steps.investigate.length === 0 ? null : (
        <>
          <h3 className={styles.subheading}>{t('finding.investigate')}</h3>
          <ol className={styles.steps}>
            {steps.investigate.map((step) => (
              <li key={step}>{format.serverText(step)}</li>
            ))}
          </ol>
        </>
      )}
      {steps.change.length === 0 ? null : (
        <>
          <h3 className={styles.subheading}>{t('finding.change')}</h3>
          {/* The numbers continue from the investigation steps, so each step has one number on the page. */}
          <ol className={styles.steps} start={steps.investigate.length + 1}>
            {steps.change.map((step) => (
              <li key={step}>{format.serverText(step)}</li>
            ))}
          </ol>
        </>
      )}
      {steps.generic ? <p className="small-note">{t('finding.genericSteps')}</p> : null}
      <p className={cx('small-note', styles.readOnly)}>{t('finding.readOnly')}</p>
    </section>
  );
}

// The limits that the rule used, with the labels and units of the rule settings. A limit of another rule, such as the
// idle limits that an oversized finding checks, has the key "<rule ID>.<limit>" and shows the name of that rule.
function Limits({ finding }: { finding: FindingDetail }) {
  const t = useT();
  const format = useFormat();
  const rules = useRules().data?.rules ?? [];
  const entries = Object.entries(finding.params);
  if (entries.length === 0) return null;
  return (
    <section className={styles.section} aria-labelledby="finding-limits">
      <h2 id="finding-limits" className="section-heading">
        {t('finding.limits')}
      </h2>
      <dl className={styles.facts}>
        {entries.map(([key, value]) => {
          const other = rules.find((item) => key.startsWith(`${item.id}.`));
          const rule = other ?? rules.find((item) => item.id === finding.rule_id);
          const name = other === undefined ? key : key.slice(other.id.length + 1);
          const param = rule?.params.find((item) => item.name === name);
          const unit = param === undefined ? '' : t('param.unit', { unit: param.unit, currency: finding.impact.currency });
          const label = param?.label ?? name;
          return (
            <Fragment key={key}>
              <dt>{other === undefined ? label : t('finding.otherRuleLimit', { rule: other.name, limit: label })}</dt>
              <dd>{withUnit(format.decimal(value), unit)}</dd>
            </Fragment>
          );
        })}
      </dl>
    </section>
  );
}

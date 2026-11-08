import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState, type SyntheticEvent } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys } from '../../api/queries.ts';
import type { Assumption, AssumptionResult, FindingDetail, MeasuredSavings as Measured, SavingsEstimate } from '../../api/types.ts';
import { SavingsBar } from '../../charts/SavingsBar.tsx';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { MeasuredSavings } from '../../components/SavingsRange.tsx';
import { compareDecimals } from '../../format/decimal.ts';
import { withUnit } from '../../format/number.ts';
import { numberProblem } from '../../format/numberField.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import styles from './FindingDetail.module.css';

const PRICES_HREF = '/settings#prices';

// The unit after a value. A money value has its currency.
function unitText(assumption: Assumption, t: Translate): string {
  return assumption.unit === 'money' || assumption.unit === 'amount' ? (assumption.currency ?? '') : t('savings.unit', { unit: assumption.unit });
}

function valueText(assumption: Assumption, t: Translate, format: Formatters): string {
  if (assumption.unit === 'text') return assumption.value === '' ? t('savings.notSet') : assumption.value;
  if (assumption.unit === 'bytes') return format.bytes(assumption.value);
  // A price for each unit has two more decimals than its currency, the same as the formula, for example "0.2300 USD".
  if (assumption.unit === 'money' && assumption.currency !== undefined) {
    return t('format.money', { number: format.rate(assumption.value, assumption.currency), currency: assumption.currency });
  }
  // A total, such as a cost each month, has the decimals of its currency.
  if (assumption.unit === 'amount' && assumption.currency !== undefined) return format.money({ amount: assumption.value, currency: assumption.currency });
  if (assumption.unit === 'number') return format.oneDecimal(assumption.value);
  return withUnit(format.decimal(assumption.value), unitText(assumption, t));
}

function allowedText(assumption: Assumption, t: Translate, format: Formatters): string | undefined {
  if (assumption.min === undefined || assumption.max === undefined) return undefined;
  if (assumption.unit === 'days') return t('savings.allowedDays', { min: format.decimal(assumption.min), max: format.decimal(assumption.max) });
  return t('savings.allowed', { min: format.decimal(assumption.min), max: format.decimal(assumption.max), unit: unitText(assumption, t) });
}

// The same checks as the server, so a value outside the range shows its error before a request (section 13.5.6).
function valueProblem(assumption: Assumption, text: string, t: Translate, format: Formatters): string | undefined {
  if (assumption.unit === 'text') return text.trim() === '' ? t('savings.typeEmpty') : undefined;
  const read = format.readNumber(text);
  if (read.value === undefined) return numberProblem(read, t, format);
  const value = read.value;
  // A whole number can end with zeros after the point, as in 30.0, the same as on the server.
  if (assumption.unit === 'days' && !/^\d+(\.0+)?$/.test(value)) return t('savings.wholeDays');
  const { min, max } = assumption;
  if (min !== undefined && max !== undefined && (compareDecimals(value, min) < 0 || compareDecimals(value, max) > 0)) {
    return t('savings.outOfRange', { min: format.decimal(min), max: format.decimal(max) });
  }
  return undefined;
}

// "How we estimated this": the formula with its inputs, the assumptions with their sources, the price, and the range.
// Only optimization findings have it.
export function SavingsSection({ finding, savings }: { finding: FindingDetail; savings: SavingsEstimate }) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  // A new estimate shows at once. The finding loads again for the new line of its history.
  const onResult = (result: AssumptionResult) => {
    client.setQueryData<FindingDetail>(keys.finding(finding.key), (current) =>
      current === undefined ? current : { ...current, savings: result.savings, impact: result.impact, priority: result.priority },
    );
    void client.invalidateQueries({ queryKey: keys.finding(finding.key) });
    void client.invalidateQueries({ queryKey: keys.findingLists });
  };
  return (
    <section className={styles.section} aria-labelledby="finding-estimate">
      <h2 id="finding-estimate" className="section-heading">
        {t('savings.title')}
      </h2>
      {savings.price_source === 'none' ? (
        <p className="text-block">
          {t('savings.noPrice')} <AppLink href={PRICES_HREF}>{t('savings.addPrice')}</AppLink>
        </p>
      ) : (
        <>
          <pre className={cx('mono', styles.formula)}>{format.serverText(savings.formula)}</pre>
          {savings.assumptions.length === 0 ? null : (
            <>
              <h3 className={styles.subheading}>{t('savings.assumptions')}</h3>
              <ul className={styles.assumptions}>
                {savings.assumptions.map((assumption) => (
                  <AssumptionRow
                    key={assumption.id}
                    findingKey={finding.key}
                    assumption={assumption}
                    suggestions={savings.type_suggestions ?? []}
                    onResult={onResult}
                  />
                ))}
              </ul>
            </>
          )}
          {/* The price source in plain words (section 13.5.6). */}
          <p>{t('savings.price', { source: savings.price_source, detail: format.serverText(savings.price_source_detail ?? '') })}</p>
          <PotentialRange savings={savings} />
        </>
      )}
    </section>
  );
}

function PotentialRange({ savings }: { savings: SavingsEstimate }) {
  const t = useT();
  const format = useFormat();
  const { low, expected, high } = savings;
  if (low === undefined || high === undefined) return null;
  return (
    <div className={styles.range}>
      <span>{t('savings.potentialLabel')}</span>
      {/* "95.75 ──●── 395.96 USD a month": the low value, the bar, and the high value with its unit. */}
      <span className={styles.rangeLine}>
        <span className="mono">{format.moneyNumber(low)}</span>
        {expected === undefined ? null : <SavingsBar low={low} expected={expected} high={high} />}
        <span>
          <span className="mono">{format.moneyNumber(high)}</span> {t('savings.rangeEnd', { currency: high.currency })}
        </span>
      </span>
      {expected === undefined ? null : (
        <span className="small-note">
          <Msg id="savings.expected" values={{ amount: <Amount money={expected} /> }} />
        </span>
      )}
    </div>
  );
}

interface AssumptionRowProps {
  findingKey: string;
  assumption: Assumption;
  // The types for "Smaller type": the SKUs of the bill and the types of your prices with the unit of the resource.
  suggestions: readonly string[];
  onResult: (result: AssumptionResult) => void;
}

// One assumption with its value and source. "Change" opens a field in the same row, so nothing below it moves.
// The range shows in the place of the source while the field is open, and an error shows in the place of the range.
function AssumptionRow({ findingKey, assumption, suggestions, onResult }: AssumptionRowProps) {
  const t = useT();
  const format = useFormat();
  const announce = useAnnounce();
  const fieldId = useId();
  const noteId = useId();
  const changeButton = useRef<HTMLButtonElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [problem, setProblem] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  // A closed field gives the focus back to its "Change" button.
  const focusChange = useRef(false);
  const changeable = assumption.source !== 'observed';

  useEffect(() => {
    if (editing) field.current?.focus();
    else if (focusChange.current) changeButton.current?.focus();
    focusChange.current = false;
  }, [editing]);

  const close = () => {
    setEditing(false);
    setProblem(undefined);
    focusChange.current = true;
  };

  const send = async (request: () => Promise<AssumptionResult>, message: string) => {
    setSaving(true);
    setError(null);
    try {
      onResult(await request());
      announce(message);
      // "Reset" hides itself after the reset, so the focus goes to "Change" in both cases.
      if (editing) close();
      else changeButton.current?.focus();
    } catch (failure) {
      // A value that the server refuses shows its fix at the field, like a value that the page refuses.
      if (failure instanceof ApiError && failure.status === 422 && failure.problem !== undefined) {
        setProblem(failure.problem.fix ?? failure.problem.detail);
        field.current?.focus();
      } else {
        setError(failure);
      }
    } finally {
      setSaving(false);
    }
  };

  const save = (event: SyntheticEvent) => {
    event.preventDefault();
    if (saving) return;
    const found = valueProblem(assumption, draft, t, format);
    setProblem(found);
    if (found !== undefined) {
      field.current?.focus();
      return;
    }
    // A number goes to the server as a decimal with a point, whatever the number format of the user.
    const value = assumption.unit === 'text' ? draft.trim() : (format.readNumber(draft).value ?? draft.trim());
    void send(() => api.setAssumption(findingKey, assumption.id, value), t('savings.saved', { name: assumption.text }));
  };

  const reset = () => {
    if (saving) return;
    void send(() => api.resetAssumption(findingKey, assumption.id), t('savings.resetDone', { name: assumption.text }));
  };

  const allowed = allowedText(assumption, t, format);
  return (
    <li className={styles.assumption}>
      <span className={styles.assumptionText} id={`${fieldId}-label`}>
        {format.serverText(assumption.text)}
      </span>
      {editing ? (
        <form className={styles.assumptionForm} onSubmit={save} noValidate>
          <span className={styles.assumptionField}>
            <input
              ref={field}
              id={fieldId}
              className={cx('input', assumption.unit === 'text' ? styles.typeInput : styles.numberInput)}
              type="text"
              inputMode={assumption.unit === 'text' ? 'text' : assumption.unit === 'days' ? 'numeric' : 'decimal'}
              list={assumption.unit === 'text' ? `${fieldId}-types` : undefined}
              value={draft}
              aria-labelledby={`${fieldId}-label`}
              aria-invalid={problem !== undefined}
              aria-describedby={noteId}
              onChange={(event) => {
                setDraft(event.target.value);
              }}
              onKeyDown={(event) => {
                if (event.key !== 'Escape') return;
                event.preventDefault();
                close();
              }}
            />
            {assumption.unit === 'text' ? (
              <datalist id={`${fieldId}-types`}>
                {suggestions.map((name) => (
                  <option key={name} value={name} />
                ))}
              </datalist>
            ) : (
              <span>{unitText(assumption, t)}</span>
            )}
          </span>
          <span id={noteId} className={problem === undefined ? 'small-note' : 'field-error'}>
            {problem ?? allowed ?? ''}
          </span>
          <span className={styles.assumptionActions}>
            <button type="submit" className="link-button" aria-disabled={saving}>
              {t('savings.save')}
            </button>
            <button type="button" className="link-button" onClick={close}>
              {t('common.cancel')}
            </button>
          </span>
        </form>
      ) : (
        <>
          <span className={assumption.unit === 'text' ? undefined : styles.numberValue}>
            {valueText(assumption, t, format)}
          </span>
          <span className={styles.assumptionSource}>{t('savings.source', { source: assumption.source })}</span>
          <span className={styles.assumptionActions}>
            {changeable ? (
              <button
                ref={changeButton}
                type="button"
                className="link-button"
                aria-label={t('savings.changeLabel', { name: assumption.text })}
                onClick={() => {
                  setDraft(assumption.unit === 'text' ? assumption.value : format.inputNumber(assumption.value));
                  setError(null);
                  setEditing(true);
                }}
              >
                {t('savings.change')}
              </button>
            ) : null}
            {assumption.source === 'user_setting' ? (
              <button
                type="button"
                className="link-button"
                aria-label={t('savings.resetLabel', { name: assumption.text })}
                aria-disabled={saving}
                onClick={reset}
              >
                {t('savings.reset')}
              </button>
            ) : null}
          </span>
        </>
      )}
      {error === null ? null : (
        <div className={styles.assumptionError}>
          <ProblemNote error={error} />
        </div>
      )}
    </li>
  );
}

// The measured result after "Mark resolved", or why it is not there yet (section 5.5, Measured savings).
export function MeasuredLine({ measured }: { measured: Measured }) {
  const t = useT();
  const format = useFormat();
  if (measured.status === 'waiting') {
    return <p>{t('savings.waiting', { date: format.dateWithYear(measured.needs_data_to) })}</p>;
  }
  if (measured.status === 'not_measurable') return <p>{t('savings.notMeasurable', { reason: measured.reason ?? '' })}</p>;
  if (measured.value === undefined) return null;
  const caveats = measured.caveats;
  return (
    <div className={styles.measured}>
      <p>
        <MeasuredSavings value={measured.value} />
      </p>
      {measured.value_per_unit === undefined ? null : (
        <p>
          <Msg
            id="savings.perUnit"
            values={{ amount: <Amount money={measured.value_per_unit} />, unit: measured.unit ?? '' }}
          />
        </p>
      )}
      {measured.confidence === undefined ? null : (
        <p>{t('savings.measuredConfidence', { value: t('confidence.word', { value: measured.confidence }) })}</p>
      )}
      {caveats.length === 0 ? null : (
        <ul className={styles.reasons}>
          {caveats.map((caveat) => (
            <li key={caveat}>{caveat}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

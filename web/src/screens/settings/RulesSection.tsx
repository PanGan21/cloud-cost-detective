import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useRules } from '../../api/queries.ts';
import type { Rule, RuleList, RuleParam, RuleSettingsRequest } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { compareDecimals } from '../../format/decimal.ts';
import { withUnit } from '../../format/number.ts';
import { numberProblem } from '../../format/numberField.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import { aboutLinks, didNotRun, ruleAnchor, skippedData } from '../findings/findingText.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { Msg } from '../../i18n/Msg.tsx';
import styles from './Settings.module.css';

type Values = Record<string, string>;

// Only the limits that differ from their default go to the server, so a later default still applies to the others.
function userValues(params: readonly RuleParam[], values: Partial<Values>): Values {
  const changed: Values = {};
  for (const param of params) {
    const value = values[param.name] ?? param.value;
    if (compareDecimals(value, param.default) !== 0) changed[param.name] = value;
  }
  return changed;
}

function currentValues(params: readonly RuleParam[]): Values {
  return Object.fromEntries(params.map((param) => [param.name, param.value]));
}

// The fields show the limits in the number format of the user.
function draftOf(params: readonly RuleParam[], format: Formatters): Values {
  return Object.fromEntries(params.map((param) => [param.name, format.inputNumber(param.value)]));
}

function paramProblem(param: RuleParam, text: string, t: Translate, format: Formatters): string | undefined {
  const read = format.readNumber(text);
  if (read.value === undefined) return numberProblem(read, t, format);
  const value = read.value;
  const decimal = format.decimal;
  const { min, max } = param;
  const low = min !== undefined && compareDecimals(value, min) < 0;
  const high = max !== undefined && compareDecimals(value, max) > 0;
  if (min !== undefined && max !== undefined) return low || high ? t('settings.paramError', { min: decimal(min), max: decimal(max) }) : undefined;
  if (low) return t('settings.paramErrorMin', { min: decimal(min) });
  if (high) return t('settings.paramErrorMax', { max: decimal(max) });
  return undefined;
}

// One row for each rule: on or off, its limits with the default next to each value, and "Reset to default" (section 13.5.10).
// `onUnsaved` tells the screen which rules have unsaved limits, so it can ask before the user leaves.
export function RulesSection({ onUnsaved }: { onUnsaved: (ruleId: string, changed: boolean) => void }) {
  const t = useT();
  const rules = useRules();
  // The section follows the run that a saved rule starts.
  const [jobId, setJobId] = useState<string>();
  useFollowJob(jobId);
  return (
    <section id="rules" className="section" aria-labelledby="settings-rules">
      <h2 id="settings-rules" className="section-heading">
        {t('settings.rules')}
      </h2>
      <p className="small-note">{t('settings.rulesHelp')}</p>
      <QueryStatus query={rules} />
      {rules.data === undefined ? null : (
        <ul className={styles.rules}>
          {rules.data.rules.map((rule) => (
            <RuleRow key={rule.id} rule={rule} onJobStarted={setJobId} onUnsaved={onUnsaved} />
          ))}
        </ul>
      )}
    </section>
  );
}

interface RuleRowProps {
  rule: Rule;
  onJobStarted: (jobId: string) => void;
  onUnsaved: (ruleId: string, changed: boolean) => void;
}

function RuleRow({ rule, onJobStarted, onUnsaved }: RuleRowProps) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const announce = useAnnounce();
  const descriptionId = useId();
  const nameId = useId();
  const stateId = useId();
  const [draft, setDraft] = useState<Values>(() => draftOf(rule.params, format));
  // The draft as it was at the last save or the last change on the server.
  const [syncedDraft, setSyncedDraft] = useState(draft);
  // New values from the server replace only the fields that the user did not change after that point.
  // The row stays mounted, so the focused button keeps focus.
  const serverValues = JSON.stringify(currentValues(rule.params));
  const [draftSource, setDraftSource] = useState(serverValues);
  if (draftSource !== serverValues) {
    const next = Object.fromEntries(
      rule.params.map((param) => {
        const typed = draft[param.name];
        return [param.name, typed === undefined || typed === syncedDraft[param.name] ? format.inputNumber(param.value) : typed];
      }),
    );
    setDraftSource(serverValues);
    setDraft(next);
    setSyncedDraft(next);
  }
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const problems = Object.fromEntries(rule.params.map((param) => [param.name, paramProblem(param, draft[param.name] ?? '', t, format)]));
  const invalid = Object.values(problems).some((problem) => problem !== undefined);
  // The limits as decimals for the API. A text that is not a number is undefined.
  const typed = Object.fromEntries(Object.entries(draft).map(([name, value]) => [name, format.readNumber(value).value]));
  const changed = rule.params.some((param) => {
    const value = typed[param.name];
    return value === undefined || compareDecimals(value, param.value) !== 0;
  });
  const atDefaults = rule.params.every((param) => compareDecimals(param.value, param.default) === 0);
  const pluginOff = rule.plugin !== undefined && rule.plugin_state !== 'on';
  const on = rule.enabled && !pluginOff;
  // A row that disappears has no unsaved changes.
  useEffect(() => {
    onUnsaved(rule.id, changed);
    return () => {
      onUnsaved(rule.id, false);
    };
  }, [onUnsaved, rule.id, changed]);

  const save = async (request: RuleSettingsRequest) => {
    if (saving) return;
    setSaving(true);
    setError(null);
    try {
      const update = await api.updateRule(rule.id, request);
      client.setQueryData<RuleList>(keys.rules, (list) =>
        list === undefined ? list : { rules: list.rules.map((item) => (item.id === update.rule.id ? update.rule : item)) },
      );
      if (update.job !== undefined) {
        onJobStarted(update.job.id);
        await client.invalidateQueries({ queryKey: keys.activeJobs });
      }
      announce(t('settings.ruleSaved', { name: rule.name }));
    } catch (failure) {
      setError(failure);
    } finally {
      setSaving(false);
    }
  };

  // A save with an invalid limit saves nothing. Focus goes to the first invalid field, and the live region says why.
  const submit = (event: SyntheticEvent<HTMLFormElement>) => {
    event.preventDefault();
    const problem = rule.params.map((param) => problems[param.name]).find((item) => item !== undefined);
    if (problem !== undefined) {
      event.currentTarget.querySelector<HTMLInputElement>('[aria-invalid="true"]')?.focus();
      announce(t('settings.notSaved', { problem }));
      return;
    }
    if (!changed || saving) return;
    setSyncedDraft(draft);
    void save({ enabled: rule.enabled, params: userValues(rule.params, typed) });
  };

  return (
    <li id={ruleAnchor(rule.id)} className={styles.rule}>
      <div className={styles.ruleHead}>
        {/* The note sits on the line of the name, so the switch of a rule does not move the rows below. */}
        <div className={styles.ruleTitle}>
          <h3 id={nameId} className={styles.ruleName}>
            {rule.name}
          </h3>
          {rule.plugin === undefined ? null : <span className={styles.pluginLabel}>{t('settings.rulePlugin', { name: rule.plugin })}</span>}
          {pluginOff ? (
            <p className={cx('small-note', styles.offNote)}>
              <Msg id="settings.rulePluginOff" values={{ plugins: <a href="#plugins">{t('settings.plugins')}</a> }} />
            </p>
          ) : rule.enabled ? null : (
            <p className={cx('small-note', styles.offNote)}>{t('settings.ruleTurnedOff')}</p>
          )}
        </div>
        <label className={styles.toggle}>
          {/* The switch of a rule whose plugin is not on is not available. Its limits stay available (section 13.5.10). */}
          <input
            type="checkbox"
            checked={on}
            // The name of the switch is the rule name and its visible state, for example "Spikes Off".
            aria-labelledby={`${nameId} ${stateId}`}
            aria-describedby={descriptionId}
            aria-disabled={saving || pluginOff}
            onChange={() => {
              if (pluginOff) return;
              void save({ enabled: !rule.enabled, params: userValues(rule.params, currentValues(rule.params)) });
            }}
          />
          <span id={stateId} className={styles.toggleState}>
            {t('settings.ruleOn', { enabled: String(on) })}
          </span>
        </label>
      </div>
      <p id={descriptionId} className="small-note">
        {rule.description}
      </p>
      {/* The switch above already says that a rule is off. */}
      {didNotRun(rule) && rule.last_run.status !== 'turned_off' && rule.last_run.reason !== undefined ? (
        <p className="small-note">{t('settings.ruleDidNotRun', { reason: rule.last_run.reason })}</p>
      ) : null}
      {skippedData(rule).map((note) => (
        <p key={note} className={cx('small-note', styles.note)}>
          {note}
          {aboutLinks(note) ? (
            <>
              {' '}
              <AppLink href="/data/resources">{t('findings.notRun.match')}</AppLink>
            </>
          ) : null}
        </p>
      ))}
      {rule.params.length === 0 ? null : (
        <form className={styles.ruleForm} onSubmit={submit} noValidate>
          {rule.params.map((param) => (
            <ParamField
              key={param.name}
              param={param}
              value={draft[param.name] ?? ''}
              problem={problems[param.name]}
              onChange={(value) => {
                setDraft({ ...draft, [param.name]: value });
              }}
            />
          ))}
          {/* The buttons use aria-disabled, because a disabled button loses focus after a save or a reset. A field with an
              error shows at once, so "Save limits" looks off until the user corrects it. A press still focuses the field. */}
          <div className="actions">
            <button type="submit" className="button" aria-disabled={saving || !changed || invalid}>
              {t('settings.ruleSave')}
            </button>
            <button
              type="button"
              className="button"
              aria-disabled={saving || atDefaults}
              onClick={() => {
                if (atDefaults || saving) return;
                setSyncedDraft(draft);
                void save({ enabled: rule.enabled, params: {} });
              }}
            >
              {t('settings.ruleReset')}
            </button>
          </div>
        </form>
      )}
      {error === null ? null : <ProblemNote error={error} />}
    </li>
  );
}

interface ParamFieldProps {
  param: RuleParam;
  value: string;
  problem: string | undefined;
  onChange: (value: string) => void;
}

function ParamField({ param, value, problem, onChange }: ParamFieldProps) {
  const t = useT();
  const format = useFormat();
  const id = useId();
  const unit = t('param.unit', { unit: param.unit, currency: t('param.billCurrency') });
  const defaultText = withUnit(format.decimal(param.default), unit);
  return (
    <div className={styles.param}>
      <label htmlFor={id}>{param.label}</label>
      <div className={styles.paramInput}>
        <input
          id={id}
          className={cx('input', styles.number)}
          type="text"
          inputMode="decimal"
          value={value}
          aria-invalid={problem !== undefined}
          aria-describedby={problem === undefined ? `${id}-help` : `${id}-error`}
          onChange={(event) => {
            onChange(event.target.value);
          }}
        />
        <span className={styles.unit}>{unit}</span>
        <span className="small-note">{t('param.default', { value: defaultText })}</span>
      </div>
      {/* The error takes the place of the help text, and the place keeps the height of both, so the fields below do not move. */}
      <div className={styles.fieldNote}>
        <p id={`${id}-help`} className={cx('small-note', problem !== undefined && styles.hiddenNote)}>
          {param.explanation}
        </p>
        {problem === undefined ? null : (
          <p id={`${id}-error`} className="field-error">
            {problem}
          </p>
        )}
      </div>
    </div>
  );
}

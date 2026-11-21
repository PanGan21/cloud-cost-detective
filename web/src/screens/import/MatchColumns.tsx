import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState, type SyntheticEvent } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useMappings } from '../../api/queries.ts';
import type { BillingField, FieldMapping, ImportDetail, ImportKind, Mapping, SetMappingRequest } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { isTimeZone, timeZoneNames } from '../../format/timeZones.ts';
import { useFormat } from '../../format/useFormat.ts';
import { COST_KIND_LABELS } from '../../i18n/labels.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { COST_KINDS } from '../../state/exploreQuery.ts';
import styles from './ImportFlow.module.css';
import {
  ALL_FIELDS,
  fieldGroups,
  fieldMapping,
  guessTagPrefix,
  hasValue,
  initialMapping,
  missingRequired,
  parsesAsTags,
  tagColumns,
  withFieldMapping,
  type FieldSpec,
} from './mappingFields.ts';

const NOT_IN_FILE = '';
const CONSTANT = 'constant';
const JOINED = 'joined';
const TAG_PREFIX = 'prefix';
const COLUMN_PREFIX = 'column:';
const PROFILE_NAME_LIMIT = 100;

function choiceOf(item: FieldMapping | undefined): string {
  if (item === undefined) return NOT_IN_FILE;
  if (item.column_prefix !== undefined) return TAG_PREFIX;
  const columns = item.columns ?? [];
  if (columns.length > 1) return JOINED;
  if (columns.length === 1) return `${COLUMN_PREFIX}${columns[0] ?? ''}`;
  return item.constant === undefined ? NOT_IN_FILE : CONSTANT;
}

// A name in quotes is a column of the file, which can have the name of a field. It stays as it is.
const FIELD_NAMES = new RegExp(`(?<!")\\b(${ALL_FIELDS.map((spec) => spec.field).join('|')})\\b(?!")`, 'g');

// The server names fields by their column names in the generic format. The user knows them by their labels here.
function withFieldLabels(error: unknown, t: Translate): unknown {
  if (!(error instanceof ApiError) || error.problem === undefined) return error;
  const labels = new Map(ALL_FIELDS.map((spec) => [spec.field as string, t(spec.label)]));
  const problem = { ...error.problem, detail: error.problem.detail.replace(FIELD_NAMES, (name) => `"${labels.get(name) ?? name}"`) };
  if (error.status === 422) problem.fix = t('mapping.serverFix');
  return new ApiError(error.kind, error.status, problem);
}

// A field of a saved profile whose column the file does not have. The flow omits the field and says why.
interface MissingColumn {
  profile: string;
  column: string;
}

// The profile mapping without the fields whose columns the file does not have, like the server fits a profile.
function fitToFile(mapping: Mapping, columns: readonly string[]): { mapping: Mapping; missing: Map<BillingField, string> } {
  const missing = new Map<BillingField, string>();
  const fields = mapping.fields.filter((item) => {
    const absent = (item.columns ?? []).find((column) => !columns.includes(column));
    if (absent !== undefined) missing.set(item.field, absent);
    return absent === undefined;
  });
  return { mapping: { ...mapping, fields }, missing };
}

const SHOWN_COLUMNS = 4;

// A profile that this import flow saved. Back and Continue update it instead of making a second one.
export interface SavedProfile {
  id: string;
  name: string;
}

interface MatchColumnsProps {
  detail: ImportDetail;
  savedProfile: SavedProfile | undefined;
  onSaved: (profile: SavedProfile) => void;
  onValidating: (jobId: string) => void;
  onBack: () => void;
  // A new file type gives a new form. It then puts the focus on the file type, where the user left it.
  focusKind?: boolean;
  onKindChanged?: () => void;
}

const KINDS: readonly ImportKind[] = ['billing', 'metrics', 'inventory'];

// Step 2: the tool proposes a column for each field, and the user fixes only what is wrong.
export function MatchColumns({ detail, savedProfile, onSaved, onValidating, onBack, focusKind = false, onKindChanged }: MatchColumnsProps) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const profiles = useMappings();
  const ids = {
    profile: useId(),
    timeZone: useId(),
    timeZoneError: useId(),
    decimal: useId(),
    saveAs: useId(),
    kind: useId(),
  };
  const kind = detail.kind;
  const groups = fieldGroups(kind);
  const proposed = initialMapping(detail.mapping, kind);
  const [mapping, setMapping] = useState<Mapping>(proposed);
  // After a new file type, the built-in profile of that type is the choice when the proposal names no profile.
  const builtIn = profiles.data?.profiles.find((profile) => profile.built_in && (profile.mapping.kind ?? 'billing') === kind);
  const proposedProfile = detail.mapping_profile_id ?? (focusKind ? (builtIn?.id ?? '') : '');
  const [profileId, setProfileId] = useState(proposedProfile);
  const [saveAs, setSaveAs] = useState(savedProfile?.name ?? '');
  const [showErrors, setShowErrors] = useState(false);
  // Counts the failed attempts to continue. Each one moves the focus to the first field with an error.
  const [failedSubmits, setFailedSubmits] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const errorRef = useRef<HTMLDivElement>(null);
  const [missingColumns, setMissingColumns] = useState<Map<BillingField, MissingColumn>>(new Map());
  const [changingKind, setChangingKind] = useState(false);
  const kindSelect = useRef<HTMLSelectElement>(null);
  useEffect(() => {
    if (focusKind) kindSelect.current?.focus();
  }, [focusKind]);
  const columnNames = detail.columns.map((column) => column.name);

  const missing = missingRequired(mapping, kind);
  const timeZoneValid = isTimeZone(mapping.source_time_zone);
  const tagPrefix = fieldMapping(mapping, 'Tags')?.column_prefix;
  const tagPrefixEmpty = tagPrefix !== undefined && tagPrefix.trim() === '';
  const updatesProfile = savedProfile !== undefined && profileId === savedProfile.id && saveAs.trim() !== '';
  const fieldsValid = missing.length === 0 && timeZoneValid && !tagPrefixEmpty;
  // A file with neither a date nor a cost column that the tool knows is often not a bill.
  const notABill =
    kind === 'billing' &&
    detail.state === 'received' &&
    !hasValue(fieldMapping(proposed, 'ChargePeriodStart')) &&
    !hasValue(fieldMapping(proposed, 'BilledCost'));

  // The error is under the long list of fields, so the focus moves to it and a screen reader reads it.
  useEffect(() => {
    if (error !== null) errorRef.current?.focus();
  }, [error]);

  useEffect(() => {
    if (failedSubmits === 0) return;
    // The browser scrolls the focused field into view, also on a small screen where the errors are far below.
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [failedSubmits]);

  const update = (field: BillingField, next: FieldMapping | undefined) => {
    setMapping(withFieldMapping(mapping, field, next));
  };

  const chooseProfile = (id: string) => {
    setProfileId(id);
    const profile = profiles.data?.profiles.find((item) => item.id === id);
    // The server proposal of the detected profile also has the columns that the header names give, for example
    // sku_description for the SKU. A second choice of the same profile gives that proposal again.
    const detectedAgain = detail.state === 'received' && id === detail.mapping_profile_id;
    let next = proposed;
    const missing = new Map<BillingField, MissingColumn>();
    if (profile !== undefined && !detectedAgain) {
      const fitted = fitToFile(profile.mapping, columnNames);
      next = initialMapping(fitted.mapping, kind);
      for (const [field, column] of fitted.missing) missing.set(field, { profile: profile.name, column });
    }
    setMissingColumns(missing);
    // The detected separator belongs to the file. A profile with no separator keeps it.
    const separator = next.decimal_separator ?? mapping.decimal_separator;
    setMapping(separator === undefined ? next : { ...next, decimal_separator: separator });
  };

  const submit = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (!fieldsValid) {
      setShowErrors(true);
      setFailedSubmits((count) => count + 1);
      return;
    }
    setBusy(true);
    setError(null);
    // An optional field with an empty value stays out of the mapping, so the server does not reject it.
    const fields = mapping.fields
      .filter(hasValue)
      .map((item) => (item.column_prefix === undefined ? item : { ...item, column_prefix: item.column_prefix.trim() }));
    const request: SetMappingRequest = { mapping: { ...mapping, fields } };
    if (profileId !== '') request.mapping_profile_id = profileId;
    if (saveAs.trim() !== '') request.save_as_profile = saveAs.trim();
    if (updatesProfile) request.update_profile = true;
    try {
      const saved = await api.setMapping(detail.id, request);
      client.setQueryData(keys.import(detail.id), saved);
      if (request.save_as_profile !== undefined && saved.mapping_profile_id !== undefined) {
        onSaved({ id: saved.mapping_profile_id, name: request.save_as_profile });
        void client.invalidateQueries({ queryKey: keys.mappings });
      }
      onValidating((await api.validateImport(detail.id)).job.id);
    } catch (failure) {
      setError(withFieldLabels(failure, t));
    } finally {
      setBusy(false);
    }
  };

  // A new file type loads a new proposal for the fields of that type (section 13.5.2).
  const chooseKind = async (next: ImportKind) => {
    if (changingKind || next === kind) return;
    setChangingKind(true);
    setError(null);
    try {
      const changed = await api.setMapping(detail.id, { kind: next, mapping: { fields: [], source_time_zone: mapping.source_time_zone } });
      onKindChanged?.();
      client.setQueryData(keys.import(detail.id), changed);
    } catch (failure) {
      setError(failure);
    } finally {
      setChangingKind(false);
    }
  };

  const chooseAnotherFile = async () => {
    setError(null);
    try {
      client.setQueryData(keys.import(detail.id), await api.cancelImport(detail.id));
      void client.invalidateQueries({ queryKey: keys.imports });
      onBack();
    } catch (failure) {
      setError(failure);
    }
  };

  // The columns that made the tool pick the profile, while the user has not changed the choice. The note stays when the
  // user continues the import later or returns to this step. A profile that this flow saved is the choice of the user.
  const detected = proposedProfile !== '' && profileId === proposedProfile && savedProfile?.id !== proposedProfile;
  const matchedColumns = [...new Set((detail.mapping?.fields ?? []).flatMap((item) => item.columns ?? []))];
  const shownColumns = matchedColumns.slice(0, SHOWN_COLUMNS);
  if (matchedColumns.length > SHOWN_COLUMNS) shownColumns.push(t('mapping.moreColumns', { count: matchedColumns.length - SHOWN_COLUMNS }));

  const rows = (specs: readonly FieldSpec[]) =>
    specs.map((spec) => (
      <FieldRow
        key={spec.field}
        spec={spec}
        detail={detail}
        // The fields under "More fields" keep their help text, so that a profile with many columns does not repeat its note.
        missing={specs === groups.more ? undefined : missingColumns.get(spec.field)}
        item={fieldMapping(mapping, spec.field)}
        showError={showErrors && missing.includes(spec.field)}
        onChange={(next) => {
          update(spec.field, next);
        }}
      />
    ));

  return (
    <form ref={formRef} className={styles.step} onSubmit={(event) => void submit(event)} noValidate>
      <div className={cx('section-header', styles.matchHeader)}>
        <h2 className="section-heading" tabIndex={-1}>
          {t('mapping.title')}
        </h2>
        <div className={styles.inline}>
          <label htmlFor={ids.kind}>{t('mapping.kind')}</label>
          {/* The select keeps the width of its longest choice, so a new type does not move it or the profile. */}
          <select
            ref={kindSelect}
            id={ids.kind}
            className={cx('select', styles.kindSelect)}
            value={kind}
            aria-disabled={changingKind}
            onChange={(event) => {
              const next = KINDS.find((item) => item === event.target.value);
              if (next !== undefined) void chooseKind(next);
            }}
          >
            {KINDS.map((item) => (
              <option key={item} value={item}>
                {t('mapping.kind.value', { kind: item })}
              </option>
            ))}
          </select>
          <label htmlFor={ids.profile}>{t('mapping.profile')}</label>
          <select
            id={ids.profile}
            className={cx('select', styles.profileSelect)}
            value={profileId}
            onChange={(event) => {
              chooseProfile(event.target.value);
            }}
          >
            <option value="">{t('mapping.detect')}</option>
            {(profiles.data?.profiles ?? []).filter((profile) => (profile.mapping.kind ?? 'billing') === kind).map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.built_in
                  ? t('data.builtIn', { name: profile.name })
                  : profile.plugin === undefined
                    ? profile.name
                    : t('data.fromPlugin', { name: profile.name, plugin: profile.plugin })}
              </option>
            ))}
          </select>
        </div>
      </div>
      {profiles.isError ? <ProblemNote error={profiles.error} /> : null}
      {/* The note keeps its line in a new proposal, so a new file type does not move the fields. */}
      <p className={cx('small-note', styles.detectNote)}>{detected && matchedColumns.length > 0 ? t('mapping.pickedBecause', { columns: format.list(shownColumns) }) : '\u00a0'}</p>
      {notABill ? (
        <div className={styles.notABill}>
          <p>
            {t('mapping.notABill')}
            {detail.suggested_kind === undefined ? null : ` ${t('mapping.suggestKind', { kind: detail.suggested_kind })}`}
          </p>
          <div className="actions">
            {detail.suggested_kind === undefined ? null : (
              <button
                type="button"
                className="button"
                aria-disabled={changingKind}
                onClick={() => {
                  if (detail.suggested_kind !== undefined) void chooseKind(detail.suggested_kind);
                }}
              >
                {t('mapping.useKind', { kind: detail.suggested_kind })}
              </button>
            )}
            <button type="button" className="button" onClick={() => void chooseAnotherFile()}>
              {t('flow.chooseAnother')}
            </button>
          </div>
        </div>
      ) : null}

      <fieldset className={styles.fields}>
        <legend className={styles.legend}>{t('mapping.required')}</legend>
        {rows(groups.required)}
      </fieldset>
      <fieldset className={styles.fields}>
        <legend className={styles.legend}>{t('mapping.optional')}</legend>
        {rows(groups.optional)}
        <div className={styles.fieldRow}>
          <label htmlFor={ids.timeZone} className={styles.fieldLabel}>
            {t('mapping.field.timeZone')}
          </label>
          <select
            id={ids.timeZone}
            className="select"
            value={mapping.source_time_zone}
            aria-invalid={showErrors && !timeZoneValid}
            aria-describedby={showErrors && !timeZoneValid ? ids.timeZoneError : undefined}
            onChange={(event) => {
              setMapping({ ...mapping, source_time_zone: event.target.value });
            }}
          >
            {timeZoneNames(mapping.source_time_zone).map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
          <span className={styles.samples}>{kind === 'billing' ? t('mapping.help.timeZone') : t('mapping.help.timeZoneTimes')}</span>
          {showErrors && !timeZoneValid ? (
            <p id={ids.timeZoneError} className={cx('field-error', styles.fieldError)}>
              {t('mapping.error.timeZone')}
            </p>
          ) : null}
        </div>
        <div className={styles.fieldRow}>
          <label htmlFor={ids.decimal} className={styles.fieldLabel}>
            {t('mapping.field.decimal')}
          </label>
          <select
            id={ids.decimal}
            className="select"
            value={mapping.decimal_separator ?? 'point'}
            onChange={(event) => {
              setMapping({
                ...mapping,
                decimal_separator: event.target.value === 'comma' ? 'comma' : 'point',
              });
            }}
          >
            <option value="point">{t('mapping.decimal.point')}</option>
            <option value="comma">{t('mapping.decimal.comma')}</option>
          </select>
          <span className={styles.samples}>{t('mapping.help.decimal')}</span>
        </div>
      </fieldset>
      {groups.more.length === 0 ? null : (
        <details className={styles.more}>
          <summary>{t('mapping.more')}</summary>
          <fieldset className={styles.fields}>
            <legend className="sr-only">{t('mapping.more')}</legend>
            {rows(groups.more)}
          </fieldset>
        </details>
      )}
      {kind === 'billing' &&
      fieldMapping(mapping, 'Tags')?.column_prefix === undefined &&
      tagColumns(detail.columns.map((column) => column.name), 'tag:').length > 0 ? (
        <p className="small-note">{t('mapping.tagColumns')}</p>
      ) : null}

      <div className={styles.fieldRow}>
        <label htmlFor={ids.saveAs} className={styles.fieldLabel}>
          {t('mapping.saveAs')}
        </label>
        <input
          id={ids.saveAs}
          className="input"
          value={saveAs}
          maxLength={PROFILE_NAME_LIMIT}
          placeholder={t('mapping.saveAsPlaceholder', { kind })}
          onChange={(event) => {
            setSaveAs(event.target.value);
          }}
        />
        {updatesProfile ? <span className={styles.samples}>{t('mapping.updatesProfile', { name: savedProfile.name })}</span> : null}
      </div>
      {showErrors && !fieldsValid ? <p className="field-error">{t('mapping.fixErrors')}</p> : null}
      {error === null ? null : (
        <div ref={errorRef} tabIndex={-1}>
          <ProblemNote error={error} />
        </div>
      )}
      <div className={styles.footer}>
        <button type="button" className="button" onClick={onBack}>
          {t('common.back')}
        </button>
        <button type="submit" className="button button-primary" disabled={busy}>
          {t('common.continue')}
        </button>
      </div>
    </form>
  );
}

interface FieldRowProps {
  spec: FieldSpec;
  detail: ImportDetail;
  // The column that the chosen profile expects for this field and the file does not have.
  missing: MissingColumn | undefined;
  item: FieldMapping | undefined;
  showError: boolean;
  onChange: (item: FieldMapping | undefined) => void;
}

function FieldRow({ spec, detail, missing, item, showError, onChange }: FieldRowProps) {
  const t = useT();
  const selectId = useId();
  const constantId = useId();
  const errorId = useId();
  const choice = choiceOf(item);
  // A row keeps the space of its value field after it showed one, so that the rows below do not move back.
  const [hadValueField, setHadValueField] = useState(choice === CONSTANT || choice === TAG_PREFIX);
  // The error stays under the field and the controls name it, so that a screen reader reads it with the field.
  const describedBy = showError && spec.error !== undefined ? errorId : undefined;
  const columns = item?.columns ?? [];
  const columnNames = detail.columns.map((column) => column.name);

  const choose = (value: string) => {
    if (value === CONSTANT || value === TAG_PREFIX) setHadValueField(true);
    if (value === NOT_IN_FILE) onChange(undefined);
    else if (value === CONSTANT) onChange({ field: spec.field, constant: spec.constant === 'costKind' ? 'actual' : '' });
    else if (value === TAG_PREFIX) onChange({ field: spec.field, column_prefix: guessTagPrefix(columnNames) });
    else if (value.startsWith(COLUMN_PREFIX)) {
      const next: FieldMapping = { field: spec.field, columns: [value.slice(COLUMN_PREFIX.length)] };
      if (item?.date_format !== undefined) next.date_format = item.date_format;
      // The list of values of a profile, for example the line item types of a CUR, stays with the field.
      if (item?.values !== undefined) next.values = item.values;
      onChange(next);
    }
  };

  let samples: string;
  let warning: string | undefined;
  if (choice === CONSTANT) {
    samples = spec.constant === 'text' && spec.help !== undefined ? t(spec.help) : '';
  } else if (choice === TAG_PREFIX) {
    const prefix = item?.column_prefix ?? '';
    const matched = tagColumns(columnNames, prefix.trim());
    samples = tagSamples(detail, matched, prefix.trim());
    if (prefix.trim() === '') warning = t('mapping.tagPrefixEmpty');
    else if (matched.length === 0) warning = t('mapping.tagPrefixNone', { prefix: prefix.trim() });
  } else if (columns.length > 0) {
    const values = columns.flatMap((name) => detail.columns.find((column) => column.name === name)?.samples ?? []).slice(0, 3);
    samples = values.map((value) => (value === '' ? t('mapping.empty') : value)).join(', ');
    if (spec.field === 'Tags' && !values.every(parsesAsTags)) warning = t('mapping.tagsWarning');
  } else if (missing !== undefined) {
    samples = t('mapping.columnMissing', { profile: missing.profile, column: missing.column });
  } else {
    samples = spec.help === undefined ? '' : t(spec.help);
  }

  let valueField = null;
  if (choice === CONSTANT) {
    valueField = (
      <ConstantInput
        id={constantId}
        spec={spec}
        describedBy={describedBy}
        value={item?.constant ?? ''}
        onChange={(constant) => {
          onChange({ field: spec.field, constant });
        }}
      />
    );
  } else if (choice === TAG_PREFIX) {
    valueField = (
      <>
        <label htmlFor={constantId} className="sr-only">
          {t('mapping.tagPrefixLabel')}
        </label>
        <input
          id={constantId}
          className="input mono"
          aria-invalid={(item?.column_prefix ?? '').trim() === ''}
          value={item?.column_prefix ?? ''}
          onChange={(event) => {
            onChange({ field: spec.field, column_prefix: event.target.value });
          }}
        />
      </>
    );
  } else if (hadValueField) {
    // A hidden copy of the value field has its exact height.
    valueField = <input className={cx('input', styles.valueSpace)} aria-hidden="true" tabIndex={-1} disabled />;
  }

  return (
    <div className={styles.fieldRow}>
      <label htmlFor={selectId} className={styles.fieldLabel}>
        {t(spec.label)}
      </label>
      <div className={styles.fieldInputs}>
        <select
          id={selectId}
          className="select"
          value={choice}
          aria-invalid={describedBy !== undefined}
          aria-describedby={describedBy}
          onChange={(event) => {
            choose(event.target.value);
          }}
        >
          <option value={NOT_IN_FILE}>{spec.field === 'x_CostKind' ? t('mapping.allActual') : t('mapping.notInFile')}</option>
          {detail.columns.map((column) => (
            <option key={column.name} value={`${COLUMN_PREFIX}${column.name}`}>
              {column.name}
            </option>
          ))}
          {choice === JOINED ? <option value={JOINED}>{t('mapping.joined', { columns: columns.join(' + ') })}</option> : null}
          {spec.field === 'Tags' ? <option value={TAG_PREFIX}>{t('mapping.tagPrefix')}</option> : null}
          {spec.constant === undefined ? null : (
            <option value={CONSTANT}>{spec.constant === 'currency' ? t('mapping.oneCurrency') : t('mapping.oneValue')}</option>
          )}
        </select>
        {valueField}
      </div>
      <span className={styles.samples}>
        {samples}
        {item?.date_format === undefined ? null : <span className="small-note"> {t('mapping.dateFormat', { format: item.date_format })}</span>}
      </span>
      {warning === undefined ? null : <p className={cx('small-note', styles.fieldError)}>{warning}</p>}
      {describedBy === undefined || spec.error === undefined ? null : (
        <p id={describedBy} className={cx('field-error', styles.fieldError)}>
          {t(spec.error)}
        </p>
      )}
    </div>
  );
}

// "team=api, env=prod": the tags of the first preview row that has any, as the server reads them.
function tagSamples(detail: ImportDetail, matched: readonly string[], prefix: string): string {
  const indexes = matched.map((name) => detail.columns.findIndex((column) => column.name === name));
  for (const row of detail.preview_rows) {
    const tags = indexes
      .filter((index) => (row[index] ?? '').trim() !== '')
      .map((index) => `${(detail.columns[index]?.name ?? '').slice(prefix.length)}=${row[index] ?? ''}`);
    if (tags.length > 0) return tags.slice(0, 3).join(', ');
  }
  return matched.slice(0, 3).join(', ');
}

interface ConstantInputProps {
  id: string;
  spec: FieldSpec;
  describedBy: string | undefined;
  value: string;
  onChange: (value: string) => void;
}

function ConstantInput({ id, spec, describedBy, value, onChange }: ConstantInputProps) {
  const t = useT();
  if (spec.constant === 'costKind') {
    return (
      <>
        <label htmlFor={id} className="sr-only">
          {t('mapping.constantLabel', { field: t(spec.label) })}
        </label>
        <select
          id={id}
          className="select"
          value={value}
          aria-invalid={describedBy !== undefined}
          aria-describedby={describedBy}
          onChange={(event) => {
            onChange(event.target.value);
          }}
        >
          {COST_KINDS.map((kind) => (
            <option key={kind} value={kind}>
              {t(COST_KIND_LABELS[kind])}
            </option>
          ))}
        </select>
      </>
    );
  }
  if (spec.constant === 'currency') {
    return (
      <>
        <label htmlFor={id} className="sr-only">
          {t('mapping.constantLabel', { field: t(spec.label) })}
        </label>
        <select
          id={id}
          className="select"
          value={value}
          aria-invalid={describedBy !== undefined}
          aria-describedby={describedBy}
          onChange={(event) => {
            onChange(event.target.value);
          }}
        >
          <option value="">{t('mapping.chooseCurrency')}</option>
          {Intl.supportedValuesOf('currency').map((code) => (
            <option key={code} value={code}>
              {code}
            </option>
          ))}
        </select>
      </>
    );
  }
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {t('mapping.constantLabel', { field: t(spec.label) })}
      </label>
      <input
        id={id}
        className="input"
        value={value}
        aria-invalid={describedBy !== undefined}
        aria-describedby={describedBy}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      />
    </>
  );
}

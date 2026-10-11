import { useQueryClient } from '@tanstack/react-query';
import { useId, useState, type SyntheticEvent } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useMappings } from '../../api/queries.ts';
import type { BillingField, FieldMapping, ImportDetail, Mapping, SetMappingRequest } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { isTimeZone, timeZoneNames } from '../../format/timeZones.ts';
import { COST_KIND_LABELS } from '../../i18n/labels.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { COST_KINDS } from '../../state/exploreQuery.ts';
import styles from './ImportFlow.module.css';
import {
  ALL_FIELDS,
  fieldMapping,
  initialMapping,
  missingRequired,
  MORE_FIELDS,
  OPTIONAL_FIELDS,
  REQUIRED_FIELDS,
  withFieldMapping,
  type FieldSpec,
} from './mappingFields.ts';

const NOT_IN_FILE = '';
const CONSTANT = 'constant';
const JOINED = 'joined';
const COLUMN_PREFIX = 'column:';
const PROFILE_NAME_LIMIT = 100;

function choiceOf(item: FieldMapping | undefined): string {
  if (item === undefined) return NOT_IN_FILE;
  const columns = item.columns ?? [];
  if (columns.length > 1) return JOINED;
  if (columns.length === 1) return `${COLUMN_PREFIX}${columns[0] ?? ''}`;
  return item.constant === undefined ? NOT_IN_FILE : CONSTANT;
}

const FIELD_NAMES = new RegExp(`\\b(${ALL_FIELDS.map((spec) => spec.field).join('|')})\\b`, 'g');

// The server names fields by their column names in the generic format. The user knows them by their labels here.
function withFieldLabels(error: unknown, t: Translate): unknown {
  if (!(error instanceof ApiError) || error.problem === undefined) return error;
  const labels = new Map(ALL_FIELDS.map((spec) => [spec.field as string, t(spec.label)]));
  const problem = { ...error.problem, detail: error.problem.detail.replace(FIELD_NAMES, (name) => `"${labels.get(name) ?? name}"`) };
  if (error.status === 422) problem.fix = t('mapping.serverFix');
  return new ApiError(error.kind, error.status, problem);
}

interface MatchColumnsProps {
  detail: ImportDetail;
  onValidating: (jobId: string) => void;
  onBack: () => void;
}

// Step 2: the tool proposes a column for each field, and the user fixes only what is wrong.
export function MatchColumns({ detail, onValidating, onBack }: MatchColumnsProps) {
  const t = useT();
  const client = useQueryClient();
  const profiles = useMappings();
  const ids = { profile: useId(), timeZone: useId(), timeZoneError: useId(), saveAs: useId() };
  const proposed = initialMapping(detail.mapping);
  const [mapping, setMapping] = useState<Mapping>(proposed);
  const [profileId, setProfileId] = useState(detail.mapping_profile_id ?? '');
  const [saveAs, setSaveAs] = useState('');
  const [showErrors, setShowErrors] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const missing = missingRequired(mapping);
  const timeZoneValid = isTimeZone(mapping.source_time_zone);
  const update = (field: BillingField, next: FieldMapping | undefined) => {
    setMapping(withFieldMapping(mapping, field, next));
  };

  const chooseProfile = (id: string) => {
    setProfileId(id);
    const profile = profiles.data?.profiles.find((item) => item.id === id);
    setMapping(profile === undefined ? proposed : initialMapping(profile.mapping));
  };

  const submit = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (missing.length > 0 || !timeZoneValid) {
      setShowErrors(true);
      return;
    }
    setBusy(true);
    setError(null);
    // An optional field with an empty value stays out of the mapping, so the server does not reject it.
    const fields = mapping.fields.filter((item) => (item.columns ?? []).length > 0 || (item.constant ?? '') !== '');
    const request: SetMappingRequest = { mapping: { ...mapping, fields } };
    if (profileId !== '') request.mapping_profile_id = profileId;
    if (saveAs.trim() !== '') request.save_as_profile = saveAs.trim();
    try {
      client.setQueryData(keys.import(detail.id), await api.setMapping(detail.id, request));
      if (request.save_as_profile !== undefined) void client.invalidateQueries({ queryKey: keys.mappings });
      onValidating((await api.validateImport(detail.id)).job.id);
    } catch (failure) {
      setError(withFieldLabels(failure, t));
    } finally {
      setBusy(false);
    }
  };

  const rows = (specs: readonly FieldSpec[]) =>
    specs.map((spec) => (
      <FieldRow
        key={spec.field}
        spec={spec}
        detail={detail}
        item={fieldMapping(mapping, spec.field)}
        showError={showErrors && missing.includes(spec.field)}
        onChange={(next) => {
          update(spec.field, next);
        }}
      />
    ));

  return (
    <form className={styles.step} onSubmit={(event) => void submit(event)} noValidate>
      <div className="section-header">
        <h2 className="section-heading">{t('mapping.title')}</h2>
        <div className={styles.inline}>
          <label htmlFor={ids.profile}>{t('mapping.profile')}</label>
          <select
            id={ids.profile}
            className="select"
            value={profileId}
            onChange={(event) => {
              chooseProfile(event.target.value);
            }}
          >
            <option value="">{t('mapping.detect')}</option>
            {(profiles.data?.profiles ?? []).map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.built_in ? t('data.builtIn', { name: profile.name }) : profile.name}
              </option>
            ))}
          </select>
        </div>
      </div>
      {profiles.isError ? <ProblemNote error={profiles.error} /> : null}

      <fieldset className={styles.fields}>
        <legend className={styles.legend}>{t('mapping.required')}</legend>
        {rows(REQUIRED_FIELDS)}
      </fieldset>
      <fieldset className={styles.fields}>
        <legend className={styles.legend}>{t('mapping.optional')}</legend>
        {rows(OPTIONAL_FIELDS)}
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
          <span className={styles.samples}>{t('mapping.help.timeZone')}</span>
          {showErrors && !timeZoneValid ? (
            <p id={ids.timeZoneError} className={cx('field-error', styles.fieldError)}>
              {t('mapping.error.timeZone')}
            </p>
          ) : null}
        </div>
      </fieldset>
      <details className={styles.more}>
        <summary>{t('mapping.more')}</summary>
        <fieldset className={styles.fields}>
          <legend className="sr-only">{t('mapping.more')}</legend>
          {rows(MORE_FIELDS)}
        </fieldset>
      </details>
      {detail.columns.some((column) => column.name.toLowerCase().startsWith('tag:')) ? (
        <p className="small-note">{t('mapping.tagColumns')}</p>
      ) : null}

      <div className={styles.inline}>
        <label htmlFor={ids.saveAs}>{t('mapping.saveAs')}</label>
        <input
          id={ids.saveAs}
          className="input"
          value={saveAs}
          maxLength={PROFILE_NAME_LIMIT}
          placeholder={t('mapping.saveAsPlaceholder')}
          onChange={(event) => {
            setSaveAs(event.target.value);
          }}
        />
      </div>
      {showErrors && (missing.length > 0 || !timeZoneValid) ? <p className="field-error">{t('mapping.fixErrors')}</p> : null}
      {error === null ? null : <ProblemNote error={error} />}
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
  item: FieldMapping | undefined;
  showError: boolean;
  onChange: (item: FieldMapping | undefined) => void;
}

function FieldRow({ spec, detail, item, showError, onChange }: FieldRowProps) {
  const t = useT();
  const selectId = useId();
  const constantId = useId();
  const errorId = useId();
  const choice = choiceOf(item);
  // The error stays under the field and the controls name it, so that a screen reader reads it with the field.
  const describedBy = showError && spec.error !== undefined ? errorId : undefined;
  const columns = item?.columns ?? [];

  const choose = (value: string) => {
    if (value === NOT_IN_FILE) onChange(undefined);
    else if (value === CONSTANT) onChange({ field: spec.field, constant: spec.constant === 'costKind' ? 'actual' : '' });
    else if (value.startsWith(COLUMN_PREFIX)) {
      const next: FieldMapping = { field: spec.field, columns: [value.slice(COLUMN_PREFIX.length)] };
      if (item?.date_format !== undefined) next.date_format = item.date_format;
      onChange(next);
    }
  };

  let samples: string;
  if (choice === CONSTANT) {
    samples = spec.constant === 'text' && spec.help !== undefined ? t(spec.help) : '';
  } else if (columns.length > 0) {
    samples = columns
      .flatMap((name) => detail.columns.find((column) => column.name === name)?.samples ?? [])
      .slice(0, 3)
      .map((value) => (value === '' ? t('mapping.empty') : value))
      .join(', ');
  } else {
    samples = spec.help === undefined ? '' : t(spec.help);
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
          {spec.constant === undefined ? null : (
            <option value={CONSTANT}>{spec.constant === 'currency' ? t('mapping.oneCurrency') : t('mapping.oneValue')}</option>
          )}
        </select>
        {choice === CONSTANT ? (
          <ConstantInput
            id={constantId}
            spec={spec}
            describedBy={describedBy}
            value={item?.constant ?? ''}
            onChange={(constant) => {
              onChange({ field: spec.field, constant });
            }}
          />
        ) : null}
      </div>
      <span className={styles.samples}>
        {samples}
        {item?.date_format === undefined ? null : <span className="small-note"> {t('mapping.dateFormat', { format: item.date_format })}</span>}
      </span>
      {describedBy === undefined || spec.error === undefined ? null : (
        <p id={describedBy} className={cx('field-error', styles.fieldError)}>
          {t(spec.error)}
        </p>
      )}
    </div>
  );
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

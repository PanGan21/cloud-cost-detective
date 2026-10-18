import { useQueryClient } from '@tanstack/react-query';
import { useBlocker, useLocation } from '@tanstack/react-router';
import { useCallback, useEffect, useId, useState, type Dispatch, type SetStateAction, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useRules, useSettings, useSuppressions, useWorkspace } from '../../api/queries.ts';
import type { Settings, Theme } from '../../api/types.ts';
import { Dialog } from '../../components/Dialog.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { formatDecimal } from '../../format/number.ts';
import { isTimeZone, timeZoneNames } from '../../format/timeZones.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { applyTheme } from '../../state/theme.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import { RulesSection } from './RulesSection.tsx';
import styles from './Settings.module.css';
import { SuppressionsSection } from './SuppressionsSection.tsx';
import { cx } from '../../components/cx.ts';

const MIB = 1_048_576;
const MAX_SETTLE_DAYS = 14;
const MIN_LOOKBACK_DAYS = 7;
const MAX_LOOKBACK_DAYS = 365;
const SECTIONS = [
  { id: 'rules', label: 'settings.rules' },
  { id: 'data', label: 'settings.data' },
  { id: 'appearance', label: 'settings.appearance' },
  { id: 'suppressions', label: 'settings.suppressions' },
  { id: 'workspace', label: 'settings.workspace' },
] as const satisfies readonly { id: string; label: MessageId }[];
const THEMES: readonly { value: Theme; label: MessageId }[] = [
  { value: 'system', label: 'settings.theme.system' },
  { value: 'light', label: 'settings.theme.light' },
  { value: 'dark', label: 'settings.theme.dark' },
];
const LOCALES = ['en-US', 'en-GB', 'en-IN', 'de-DE', 'fr-FR', 'es-ES', 'it-IT', 'nl-NL', 'pt-BR', 'sv-SE', 'pl-PL', 'ja-JP', 'zh-CN', 'ko-KR'];
const NUMBER_EXAMPLE = '-1234.5';

// One page with sections and a list of anchors (section 13.5.10). This release has the Rules, Data, Appearance,
// Suppressions, and Workspace sections.
export function SettingsScreen() {
  const t = useT();
  const settings = useSettings();
  // The sections appear together when their data is in, so that a late section does not push the others down.
  const loading = [settings, useRules(), useSuppressions(), useWorkspace()].some((query) => query.isPending);
  useScrollToAnchor(!loading);
  // One settings save at a time, so that a save never sends the old values of the other section.
  const saving = useState(false);
  const [unsaved, markUnsaved] = useUnsaved();
  return (
    <div className="page">
      <h1 className="screen-title">{t('settings.title')}</h1>
      <p className={styles.notice}>{t('settings.readOnly')}</p>
      <div className={styles.layout}>
        <nav aria-label={t('settings.sections')} className={styles.anchors}>
          <ul>
            {SECTIONS.map((section) => (
              <li key={section.id}>
                <a href={`#${section.id}`}>{t(section.label)}</a>
              </li>
            ))}
          </ul>
        </nav>
        <div className={styles.content}>
          {loading ? (
            <p>{t('common.loading')}</p>
          ) : (
            <>
              <RulesSection onUnsaved={markUnsaved} />
              <QueryStatus query={settings} />
              {settings.data === undefined ? null : (
                <>
                  <DataForm settings={settings.data} saving={saving} onUnsaved={markUnsaved} />
                  <AppearanceForm settings={settings.data} saving={saving} onUnsaved={markUnsaved} />
                </>
              )}
              <SuppressionsSection />
              <WorkspaceSection />
            </>
          )}
        </div>
      </div>
      <LeaveDialog unsaved={unsaved.size > 0} />
    </div>
  );
}

type MarkUnsaved = (part: string, changed: boolean) => void;

// Tells the screen whether a part has changes that are not saved. A part that goes away has none.
function useUnsavedMark(onUnsaved: MarkUnsaved, part: string, changed: boolean) {
  useEffect(() => {
    onUnsaved(part, changed);
    return () => {
      onUnsaved(part, false);
    };
  }, [onUnsaved, part, changed]);
}

// The parts of the page with changes that are not saved: a rule ID, "data", or "appearance".
function useUnsaved(): [ReadonlySet<string>, MarkUnsaved] {
  const [unsaved, setUnsaved] = useState<ReadonlySet<string>>(new Set());
  const mark = useCallback<MarkUnsaved>((part, changed) => {
    setUnsaved((current) => {
      if (current.has(part) === changed) return current;
      const next = new Set(current);
      if (changed) next.add(part);
      else next.delete(part);
      return next;
    });
  }, []);
  return [unsaved, mark];
}

// Asks before the user leaves the page with changes that are not saved, in every section the same way.
// A section anchor such as "#data" stays on the page, so only a change of page asks.
function LeaveDialog({ unsaved }: { unsaved: boolean }) {
  const t = useT();
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) => current.pathname !== next.pathname,
    enableBeforeUnload: unsaved,
    disabled: !unsaved,
    withResolver: true,
  });
  if (blocker.status !== 'blocked') return null;
  return (
    <Dialog
      title={t('settings.unsavedTitle')}
      onClose={blocker.reset}
      actions={
        <>
          <button type="button" className="button button-primary" onClick={blocker.reset}>
            {t('settings.stay')}
          </button>
          <button type="button" className="button" onClick={blocker.proceed}>
            {t('settings.leave')}
          </button>
        </>
      }
    >
      <p>{t('settings.unsavedText')}</p>
    </Dialog>
  );
}

// The sections appear after the page loads, so the page scrolls to the anchor of the address itself.
// A link to a rule, such as "/settings#rule-anomaly-spike", also focuses the switch of the rule.
function useScrollToAnchor(loaded: boolean) {
  const hash = useLocation({ select: (location) => location.hash });
  useEffect(() => {
    if (!loaded || hash === '') return;
    const target = document.getElementById(hash);
    target?.scrollIntoView({ block: 'start' });
    if (hash.startsWith('rule-')) target?.querySelector<HTMLInputElement>('input[type="checkbox"]')?.focus({ preventScroll: true });
  }, [loaded, hash]);
}

interface Draft {
  settleWindowDays: number;
  lookbackWindowDays: number;
  reportingTimeZone: string;
  uploadLimitMib: number;
  numberFormat: string;
  theme: Theme;
}

function sameDraft(a: Draft, b: Draft, fields: readonly (keyof Draft)[]): boolean {
  return fields.every((field) => Object.is(a[field], b[field]));
}

const DATA_FIELDS = ['settleWindowDays', 'lookbackWindowDays', 'reportingTimeZone', 'uploadLimitMib'] as const;
const APPEARANCE_FIELDS = ['numberFormat', 'theme'] as const;

function draftOf(settings: Settings): Draft {
  return {
    settleWindowDays: settings.settle_window_days,
    lookbackWindowDays: settings.lookback_window_days,
    reportingTimeZone: settings.reporting_time_zone,
    uploadLimitMib: Math.floor(settings.upload_limit_bytes / MIB),
    numberFormat: settings.number_format,
    theme: settings.theme,
  };
}

interface Problems {
  settle?: MessageId;
  lookback?: MessageId;
  timeZone?: MessageId;
  upload?: MessageId;
}

function problemsOf(draft: Draft): Problems {
  const problems: Problems = {};
  if (!Number.isInteger(draft.settleWindowDays) || draft.settleWindowDays < 0 || draft.settleWindowDays > MAX_SETTLE_DAYS) {
    problems.settle = 'settings.error.settle';
  }
  if (!Number.isInteger(draft.lookbackWindowDays) || draft.lookbackWindowDays < MIN_LOOKBACK_DAYS || draft.lookbackWindowDays > MAX_LOOKBACK_DAYS) {
    problems.lookback = 'settings.error.lookback';
  }
  if (!isTimeZone(draft.reportingTimeZone)) problems.timeZone = 'settings.error.timeZone';
  if (!Number.isInteger(draft.uploadLimitMib) || draft.uploadLimitMib < 1) problems.upload = 'settings.error.upload';
  return problems;
}

// The help text of a field, or its error in the same place. The place keeps the height of both, so the fields below
// do not move. For aria-describedby.
function FieldNotes({ id, help, problem }: { id: string; help: string; problem: MessageId | undefined }) {
  const t = useT();
  return (
    <div className={styles.fieldNote}>
      <p id={`${id}-help`} className={cx('small-note', problem !== undefined && styles.hiddenNote)}>
        {help}
      </p>
      {problem === undefined ? null : (
        <p id={`${id}-error`} className="field-error">
          {t(problem)}
        </p>
      )}
    </div>
  );
}

function describedBy(id: string, problem: MessageId | undefined): string {
  return problem === undefined ? `${id}-help` : `${id}-error`;
}

// The settings sections save one at a time. The state belongs to the screen.
type SavingState = [boolean, Dispatch<SetStateAction<boolean>>];

// Saves the fields of one section with the latest saved values of the other fields.
function useSaveSettings(fallback: Settings, savedText: MessageId, [saving, setSaving]: SavingState) {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [error, setError] = useState<unknown>(null);
  const [jobId, setJobId] = useState<string>();
  // A new settle window or lookback window starts an analysis run. Its end changes the findings and the rule notes.
  useFollowJob(jobId);
  // Gives the saved settings, or undefined when nothing was saved.
  const save = async (patch: Partial<Settings>): Promise<Settings | undefined> => {
    if (saving) return undefined;
    setSaving(true);
    setError(null);
    try {
      const latest = client.getQueryData<Settings>(keys.settings) ?? fallback;
      const { job: started, ...saved } = await api.updateSettings({ ...latest, ...patch });
      client.setQueryData(keys.settings, saved);
      // A new settle window changes the reference date, so coverage and every analytics answer can change.
      await client.invalidateQueries({ predicate: (query) => query.queryKey[0] !== 'settings' && query.queryKey[0] !== 'jobs' });
      if (started !== undefined) {
        setJobId(started.id);
        await client.invalidateQueries({ queryKey: keys.activeJobs });
      }
      announce(t(savedText));
      return saved;
    } catch (failure) {
      setError(failure);
      return undefined;
    } finally {
      setSaving(false);
    }
  };
  return { save, saving, error };
}

const FIELD_ORDER = ['settle', 'lookback', 'timeZone', 'upload'] as const;

// The Data section has its own Save, like each rule. An invalid save moves focus to the first invalid field and says why.
interface FormProps {
  settings: Settings;
  saving: SavingState;
  onUnsaved: MarkUnsaved;
}

function DataForm({ settings, saving: savingState, onUnsaved }: FormProps) {
  const t = useT();
  const announce = useAnnounce();
  const ids = { settle: useId(), lookback: useId(), timeZone: useId(), upload: useId() };
  const [draft, setDraft] = useState(() => draftOf(settings));
  const { save, saving, error } = useSaveSettings(settings, 'settings.dataSaved', savingState);
  const problems = problemsOf(draft);
  // The values at load or at the last save. A refetch, for example after a save in another window, does not change them.
  const [base, setBase] = useState(draft);
  const changed = !sameDraft(draft, base, DATA_FIELDS);
  useUnsavedMark(onUnsaved, 'data', changed);
  const saveAndKeep = async (patch: Partial<Settings>) => {
    const saved = await save(patch);
    if (saved !== undefined) setBase(draftOf(saved));
  };
  const set = (patch: Partial<Draft>) => {
    setDraft({ ...draft, ...patch });
  };

  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    const first = FIELD_ORDER.find((field) => problems[field] !== undefined);
    if (first !== undefined) {
      document.getElementById(ids[first])?.focus();
      const problem = problems[first];
      if (problem !== undefined) announce(t('settings.notSaved', { problem: t(problem) }));
      return;
    }
    void saveAndKeep({
      settle_window_days: draft.settleWindowDays,
      lookback_window_days: draft.lookbackWindowDays,
      reporting_time_zone: draft.reportingTimeZone,
      upload_limit_bytes: draft.uploadLimitMib * MIB,
    });
  };

  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      <section id="data" className="section" aria-labelledby="settings-data">
        <h2 id="settings-data" className="section-heading">
          {t('settings.data')}
        </h2>
        <div className={styles.field}>
          <label htmlFor={ids.settle}>{t('settings.settle')}</label>
          <input
            id={ids.settle}
            className={cx('input', styles.number)}
            type="number"
            min={0}
            max={MAX_SETTLE_DAYS}
            step={1}
            value={Number.isNaN(draft.settleWindowDays) ? '' : draft.settleWindowDays}
            aria-invalid={problems.settle !== undefined}
            aria-describedby={describedBy(ids.settle, problems.settle)}
            onChange={(event) => {
              set({ settleWindowDays: event.target.valueAsNumber });
            }}
          />
          <FieldNotes id={ids.settle} help={t('settings.settleHelp')} problem={problems.settle} />
        </div>
        <div className={styles.field}>
          <label htmlFor={ids.lookback}>{t('settings.lookback')}</label>
          <input
            id={ids.lookback}
            className={cx('input', styles.number)}
            type="number"
            min={MIN_LOOKBACK_DAYS}
            max={MAX_LOOKBACK_DAYS}
            step={1}
            value={Number.isNaN(draft.lookbackWindowDays) ? '' : draft.lookbackWindowDays}
            aria-invalid={problems.lookback !== undefined}
            aria-describedby={describedBy(ids.lookback, problems.lookback)}
            onChange={(event) => {
              set({ lookbackWindowDays: event.target.valueAsNumber });
            }}
          />
          <FieldNotes id={ids.lookback} help={t('settings.lookbackHelp')} problem={problems.lookback} />
        </div>
        <div className={styles.field}>
          <label htmlFor={ids.timeZone}>{t('settings.timeZone')}</label>
          <select
            id={ids.timeZone}
            className="select"
            value={draft.reportingTimeZone}
            aria-invalid={problems.timeZone !== undefined}
            aria-describedby={describedBy(ids.timeZone, problems.timeZone)}
            onChange={(event) => {
              set({ reportingTimeZone: event.target.value });
            }}
          >
            {timeZoneNames(draft.reportingTimeZone).map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
          <FieldNotes id={ids.timeZone} help={t('settings.timeZoneHelp')} problem={problems.timeZone} />
        </div>
        <div className={styles.field}>
          <label htmlFor={ids.upload}>{t('settings.upload')}</label>
          <input
            id={ids.upload}
            className={cx('input', styles.number)}
            type="number"
            min={1}
            step={1}
            value={Number.isNaN(draft.uploadLimitMib) ? '' : draft.uploadLimitMib}
            aria-invalid={problems.upload !== undefined}
            aria-describedby={describedBy(ids.upload, problems.upload)}
            onChange={(event) => {
              set({ uploadLimitMib: event.target.valueAsNumber });
            }}
          />
          <FieldNotes id={ids.upload} help={t('settings.uploadHelp')} problem={problems.upload} />
        </div>
        {error === null ? null : <ProblemNote error={error} />}
        {/* aria-disabled, not disabled, so that a press on Save with an invalid field says what to fix. */}
        <div>
          <button type="submit" className="button button-primary" aria-disabled={saving}>
            {t('settings.saveData')}
          </button>
        </div>
      </section>
    </form>
  );
}

function AppearanceForm({ settings, saving: savingState, onUnsaved }: FormProps) {
  const t = useT();
  const ids = { numberFormat: useId(), language: useId(), theme: useId() };
  const [draft, setDraft] = useState(() => draftOf(settings));
  const { save, saving, error } = useSaveSettings(settings, 'settings.appearanceSaved', savingState);
  const [base, setBase] = useState(draft);
  const changed = !sameDraft(draft, base, APPEARANCE_FIELDS);
  useUnsavedMark(onUnsaved, 'appearance', changed);
  const client = useQueryClient();
  // The page shows a chosen theme at once. Until Save, leaving the page brings back the theme that is saved now.
  useEffect(() => {
    applyTheme(draft.theme);
    return () => {
      applyTheme(client.getQueryData<Settings>(keys.settings)?.theme ?? 'system');
    };
  }, [draft.theme, client]);
  const saveAndKeep = async (patch: Partial<Settings>) => {
    const saved = await save(patch);
    if (saved !== undefined) setBase(draftOf(saved));
  };
  const set = (patch: Partial<Draft>) => {
    setDraft({ ...draft, ...patch });
  };

  return (
    <form
      className={styles.form}
      onSubmit={(event) => {
        event.preventDefault();
        void saveAndKeep({
          number_format: draft.numberFormat,
          theme: draft.theme,
        });
      }}
      noValidate
    >
      <section id="appearance" className="section" aria-labelledby="settings-appearance">
        <h2 id="settings-appearance" className="section-heading">
          {t('settings.appearance')}
        </h2>
        <fieldset className={styles.fieldset}>
          <legend>{t('settings.theme')}</legend>
          {THEMES.map((theme) => (
            <label key={theme.value} className={styles.radio}>
              <input
                type="radio"
                name={ids.theme}
                checked={draft.theme === theme.value}
                onChange={() => {
                  set({ theme: theme.value });
                }}
              />
              {t(theme.label)}
            </label>
          ))}
        </fieldset>
        <div className={styles.field}>
          <label htmlFor={ids.numberFormat}>{t('settings.numberFormat')}</label>
          <select
            id={ids.numberFormat}
            className="select"
            value={draft.numberFormat}
            onChange={(event) => {
              set({ numberFormat: event.target.value });
            }}
          >
            <option value="system">{t('settings.numberFormat.system', { example: formatDecimal(navigator.language, NUMBER_EXAMPLE, { fractionDigits: { min: 2, max: 2 }, signed: false }) })}</option>
            {[...new Set([...LOCALES, ...(draft.numberFormat === 'system' ? [] : [draft.numberFormat])])].map((locale) => (
              <option key={locale} value={locale}>
                {t('settings.numberFormat.locale', {
                  locale,
                  example: formatDecimal(locale, NUMBER_EXAMPLE, { fractionDigits: { min: 2, max: 2 }, signed: false }),
                })}
              </option>
            ))}
          </select>
        </div>
        <div className={styles.field}>
          <label htmlFor={ids.language}>{t('settings.language')}</label>
          <select id={ids.language} className="select" value="en" disabled>
            <option value="en">{t('settings.language.english')}</option>
          </select>
          <p className="small-note">{t('settings.languageHelp')}</p>
        </div>
        {error === null ? null : <ProblemNote error={error} />}
        <div>
          <button type="submit" className="button button-primary" aria-disabled={saving}>
            {t('settings.saveAppearance')}
          </button>
        </div>
      </section>
    </form>
  );
}

function WorkspaceSection() {
  const t = useT();
  const workspace = useWorkspace();
  return (
    <section id="workspace" className="section" aria-labelledby="settings-workspace">
      <h2 id="settings-workspace" className="section-heading">
        {t('settings.workspace')}
      </h2>
      <QueryStatus query={workspace} />
      {workspace.data === undefined ? null : (
        <dl className={styles.facts}>
          <dt>{t('settings.workspaceName')}</dt>
          <dd>{workspace.data.name}</dd>
          <dt>{t('settings.workspaceFolder')}</dt>
          <dd className="mono">{workspace.data.path}</dd>
          <dt>{t('settings.version')}</dt>
          <dd className="mono">{workspace.data.version}</dd>
        </dl>
      )}
      <p className="small-note">
        <Msg
          id="settings.workspaceHelp"
          values={{
            command: <code className={styles.code}>ccd</code>,
            option: <code className={styles.code}>--workspace</code>,
          }}
        />
      </p>
    </section>
  );
}

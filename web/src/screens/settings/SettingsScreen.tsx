import { useQueryClient } from '@tanstack/react-query';
import { useBlocker, useLocation } from '@tanstack/react-router';
import { useCallback, useEffect, useId, useState, type Dispatch, type SetStateAction, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useAiSettings, useConnections, useConnectors, usePlugins, usePrices, useRules, useSettings, useSuppressions, useWorkspace } from '../../api/queries.ts';
import type { Settings, Theme } from '../../api/types.ts';
import { Dialog } from '../../components/Dialog.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { formatDecimal, withUnit } from '../../format/number.ts';
import { isTimeZone, timeZoneNames } from '../../format/timeZones.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { applyTheme } from '../../state/theme.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import { AiSection } from './AiSection.tsx';
import { ConnectionsSection } from './ConnectionsSection.tsx';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { describedBy } from '../../components/describedBy.ts';
import { PluginsSection } from './PluginsSection.tsx';
import { PricesSection } from './PricesSection.tsx';
import { RulesSection } from './RulesSection.tsx';
import { useUnsavedMark, type MarkUnsaved } from './settingsForm.ts';
import styles from './Settings.module.css';
import { SuppressionsSection } from './SuppressionsSection.tsx';
import { cx } from '../../components/cx.ts';

const MIB = 1_048_576;
const MAX_SETTLE_DAYS = 14;
const MIN_LOOKBACK_DAYS = 7;
const MAX_LOOKBACK_DAYS = 365;
const DEFAULT_SETTLE_DAYS = '2';
const DEFAULT_LOOKBACK_DAYS = '90';
const DEFAULT_UPLOAD_MIB = '2048';
const SECTIONS = [
  { id: 'ai', label: 'settings.ai' },
  { id: 'rules', label: 'settings.rules' },
  { id: 'data', label: 'settings.data' },
  { id: 'appearance', label: 'settings.appearance' },
  { id: 'suppressions', label: 'settings.suppressions' },
  { id: 'prices', label: 'settings.prices' },
  { id: 'connections', label: 'settings.connections' },
  { id: 'workspace', label: 'settings.workspace' },
  { id: 'plugins', label: 'settings.plugins' },
] as const satisfies readonly { id: string; label: MessageId }[];
const THEMES: readonly { value: Theme; label: MessageId }[] = [
  { value: 'system', label: 'settings.theme.system' },
  { value: 'light', label: 'settings.theme.light' },
  { value: 'dark', label: 'settings.theme.dark' },
];
const LOCALES = ['en-US', 'en-GB', 'en-IN', 'de-DE', 'fr-FR', 'es-ES', 'it-IT', 'nl-NL', 'pt-BR', 'sv-SE', 'pl-PL', 'ja-JP', 'zh-CN', 'ko-KR'];
const NUMBER_EXAMPLE = '-1234.5';

// One page with sections and a list of anchors (section 13.5.10). This release has the AI assistant, Rules, Data,
// Appearance, Suppressions, Prices, Connections, Workspace, and Plugins sections.
export function SettingsScreen() {
  const t = useT();
  const settings = useSettings();
  const aiSettings = useAiSettings();
  // The sections appear together when their data is in, so that a late section does not push the others down.
  const loading = [settings, aiSettings, useRules(), useSuppressions(), usePrices(), useConnections(), useConnectors(), useWorkspace(), usePlugins()].some(
    (query) => query.isPending,
  );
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
              <QueryStatus query={aiSettings} />
              {aiSettings.data === undefined ? null : <AiSection settings={aiSettings.data} onUnsaved={markUnsaved} />}
              <RulesSection onUnsaved={markUnsaved} />
              <QueryStatus query={settings} />
              {settings.data === undefined ? null : (
                <>
                  <DataForm settings={settings.data} saving={saving} onUnsaved={markUnsaved} />
                  <AppearanceForm settings={settings.data} saving={saving} onUnsaved={markUnsaved} />
                </>
              )}
              <SuppressionsSection />
              <PricesSection />
              <ConnectionsSection />
              <WorkspaceSection />
              <PluginsSection />
            </>
          )}
        </div>
      </div>
      <LeaveDialog unsaved={unsaved.size > 0} />
    </div>
  );
}

// The parts of the page with unsaved changes: a rule ID, "data", or "appearance".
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

// Asks before the user leaves the page with unsaved changes, in every section the same way.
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
    // "Edit in Settings" links to the Edit button of a connection, so the page scrolls to the row of the button.
    (target?.closest('tr') ?? target)?.scrollIntoView({ block: 'start' });
    // A link to a section, such as "Settings > Plugins" in a connection panel, focuses its heading when it can take focus.
    if (target?.tagName === 'SECTION') target.querySelector<HTMLElement>('h2[tabindex="-1"]')?.focus({ preventScroll: true });
    if (hash.startsWith('rule-')) target?.querySelector<HTMLElement>('input[type="checkbox"]')?.focus({ preventScroll: true });
    // A link to a connection row, such as "Test it in Settings", focuses its "Test", or its "Edit" when it cannot be tested.
    if (hash.startsWith('connection-')) {
      const control = target instanceof HTMLButtonElement ? target : (target?.querySelector<HTMLElement>('button[data-connection-test]') ?? target?.querySelector<HTMLElement>('button'));
      control?.focus({ preventScroll: true });
    }
  }, [loaded, hash]);
}

// The numbers are text as the user types them, like the rule limits, so a wrong value stays visible with its error.
interface Draft {
  settleWindowDays: string;
  lookbackWindowDays: string;
  reportingTimeZone: string;
  uploadLimitMib: string;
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
    settleWindowDays: String(settings.settle_window_days),
    lookbackWindowDays: String(settings.lookback_window_days),
    reportingTimeZone: settings.reporting_time_zone,
    uploadLimitMib: String(Math.floor(settings.upload_limit_bytes / MIB)),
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

// A whole number in the range, or undefined for other text.
function wholeNumber(text: string, min: number, max = Number.MAX_SAFE_INTEGER): number | undefined {
  const value = text.trim();
  if (!/^\d+$/.test(value)) return undefined;
  const number = Number.parseInt(value, 10);
  return number >= min && number <= max ? number : undefined;
}

function problemsOf(draft: Draft): Problems {
  const problems: Problems = {};
  if (wholeNumber(draft.settleWindowDays, 0, MAX_SETTLE_DAYS) === undefined) problems.settle = 'settings.error.settle';
  if (wholeNumber(draft.lookbackWindowDays, MIN_LOOKBACK_DAYS, MAX_LOOKBACK_DAYS) === undefined) problems.lookback = 'settings.error.lookback';
  if (!isTimeZone(draft.reportingTimeZone)) problems.timeZone = 'settings.error.timeZone';
  if (wholeNumber(draft.uploadLimitMib, 1) === undefined) problems.upload = 'settings.error.upload';
  return problems;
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
  // Gives the saved settings, or undefined when it saved nothing.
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
      settle_window_days: Number.parseInt(draft.settleWindowDays, 10),
      lookback_window_days: Number.parseInt(draft.lookbackWindowDays, 10),
      reporting_time_zone: draft.reportingTimeZone,
      upload_limit_bytes: Number.parseInt(draft.uploadLimitMib, 10) * MIB,
    });
  };

  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      <section id="data" className="section" aria-labelledby="settings-data">
        <h2 id="settings-data" className="section-heading">
          {t('settings.data')}
        </h2>
        <WholeNumberField
          id={ids.settle}
          label={t('settings.settle')}
          unit={t('param.unit', { unit: 'days', currency: '' })}
          defaultValue={DEFAULT_SETTLE_DAYS}
          value={draft.settleWindowDays}
          help={t('settings.settleHelp')}
          problem={problems.settle}
          onChange={(value) => {
            set({ settleWindowDays: value });
          }}
        />
        <WholeNumberField
          id={ids.lookback}
          label={t('settings.lookback')}
          unit={t('param.unit', { unit: 'days', currency: '' })}
          defaultValue={DEFAULT_LOOKBACK_DAYS}
          value={draft.lookbackWindowDays}
          help={t('settings.lookbackHelp')}
          problem={problems.lookback}
          onChange={(value) => {
            set({ lookbackWindowDays: value });
          }}
        />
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
          <FieldNotes id={ids.timeZone} help={t('settings.timeZoneHelp')} problem={problems.timeZone === undefined ? undefined : t(problems.timeZone)} />
        </div>
        <WholeNumberField
          id={ids.upload}
          label={t('settings.upload')}
          unit={t('settings.uploadUnit')}
          defaultValue={DEFAULT_UPLOAD_MIB}
          value={draft.uploadLimitMib}
          help={t('settings.uploadHelp')}
          problem={problems.upload}
          onChange={(value) => {
            set({ uploadLimitMib: value });
          }}
        />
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

interface WholeNumberFieldProps {
  id: string;
  label: string;
  unit: string;
  defaultValue: string;
  value: string;
  help: string;
  problem: MessageId | undefined;
  onChange: (value: string) => void;
}

// A number field with the same input, unit, and default as the rule limits, so all limits on the page look alike.
// The default has no group separators, because the field accepts only digits and the user can copy it.
function WholeNumberField({ id, label, unit, defaultValue, value, help, problem, onChange }: WholeNumberFieldProps) {
  const t = useT();
  return (
    <div className={styles.param}>
      <label htmlFor={id}>{label}</label>
      <div className={styles.paramInput}>
        <input
          id={id}
          className={cx('input', styles.number)}
          type="text"
          inputMode="numeric"
          value={value}
          aria-invalid={problem !== undefined}
          aria-describedby={describedBy(id, problem)}
          onChange={(event) => {
            onChange(event.target.value);
          }}
        />
        <span className={styles.unit}>{unit}</span>
        <span className="small-note">{t('param.default', { value: withUnit(defaultValue, unit) })}</span>
      </div>
      <FieldNotes id={id} help={help} problem={problem === undefined ? undefined : t(problem)} />
    </div>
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
  // The page shows a chosen theme at once. Until Save, a change of page restores the saved theme.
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
          {/* The page shows a new theme at once. The note keeps its place when hidden, so nothing below moves. */}
          <p className={cx('small-note', draft.theme === base.theme && styles.hiddenNote)} aria-hidden={draft.theme === base.theme}>
            {t('settings.themePreview')}
          </p>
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

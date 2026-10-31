import { useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type SyntheticEvent } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useAiLog } from '../../api/queries.ts';
import type { AiModelTest, AiSettings, AiSettingsResponse, KeyStore } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { aiProblems, AI_FIELD_ORDER, hostOf, isLocalEndpoint, shownProblems, sizeParts, tagKeysOf, type AiDraft, type AiProblems } from './aiSettings.ts';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { describedBy } from '../../components/describedBy.ts';
import styles from './Settings.module.css';
import { useUnsavedMark, type MarkUnsaved } from './settingsForm.ts';

const LOCAL_ENDPOINT = 'http://127.0.0.1:11434/v1';
const HOSTED_ENDPOINT = 'https://api.openai.com/v1';
const AI_LOG_PATH = '/settings/ai-log';

const KEY_STORE_TEXT: Record<KeyStore, MessageId | undefined> = {
  none: undefined,
  keychain: 'settings.ai.keyKeychain',
  file: 'settings.ai.keyFile',
  env: 'settings.ai.keyEnv',
};

function draftOf(settings: AiSettingsResponse): AiDraft {
  return {
    endpoint: settings.endpoint,
    model: settings.model,
    key: '',
    shareAccountIds: settings.share_account_ids,
    shareResourceIds: settings.share_resource_ids,
    tagKeys: settings.tag_keys.join(', '),
    askBeforeNewProvider: settings.ask_before_new_provider,
  };
}

function sameDraft(a: AiDraft, b: AiDraft): boolean {
  return (Object.keys(a) as (keyof AiDraft)[]).every((field) => a[field] === b[field]);
}

function settingsOf(saved: AiSettingsResponse, draft: AiDraft): AiSettings {
  return {
    enabled: saved.enabled,
    endpoint: draft.endpoint.trim(),
    model: draft.model.trim(),
    share_account_ids: draft.shareAccountIds,
    share_resource_ids: draft.shareResourceIds,
    tag_keys: tagKeysOf(draft.tagKeys),
    ask_before_new_provider: draft.askBeforeNewProvider,
    context_tokens: saved.context_tokens,
    answer_tokens: saved.answer_tokens,
    request_timeout_seconds: saved.request_timeout_seconds,
  };
}

// The stored key never goes to another host. The server says whether the key is for the saved address. While the
// user edits the address, a new host means the key no longer fits, so the section says so before Save.
function keyStored(settings: AiSettingsResponse): boolean {
  return settings.api_key_set && (settings.api_key_store === 'keychain' || settings.api_key_store === 'file');
}

function keyForOtherHost(settings: AiSettingsResponse, draft: AiDraft): boolean {
  if (!keyStored(settings) || draft.key.trim() !== '') return false;
  const sameHost = hostOf(draft.endpoint) === hostOf(settings.endpoint);
  return sameHost ? settings.api_key_other_host : !settings.api_key_other_host;
}

function passed(test: AiModelTest | undefined): boolean {
  return test?.mode === 'tool' || test?.mode === 'guided';
}

// The server rejects an address that holds a secret or is not https. Its message belongs at the address field.
function isEndpointProblem(error: unknown): error is ApiError {
  return error instanceof ApiError && error.status === 422 && error.problem?.type === 'ai-endpoint-invalid';
}

// A test that the server refuses because the stored key is for another address. The key field already says so.
function isKeyForOtherHost(error: unknown, saved: AiSettingsResponse | undefined): boolean {
  return error instanceof ApiError && error.status === 409 && error.problem?.type === 'ai-not-ready' && saved?.api_key_other_host === true;
}

// The AI assistant section, first in Settings (section 13.5.10). "Save and test model" is its one primary action.
// The user can enable the assistant only after a test passed.
export function AiSection({ settings, onUnsaved }: { settings: AiSettingsResponse; onUnsaved: MarkUnsaved }) {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const ids = { endpoint: useId(), model: useId(), key: useId(), tags: useId(), provider: useId(), enabled: useId(), enabledState: useId() };
  const [draft, setDraft] = useState(() => draftOf(settings));
  const [base, setBase] = useState(draft);
  const [busy, setBusy] = useState<'testing' | 'switching' | 'key' | undefined>(undefined);
  const [error, setError] = useState<unknown>(null);
  // The address problem of the server shows at the field until the user changes the address.
  const [serverEndpoint, setServerEndpoint] = useState<string | undefined>(undefined);
  const allProblems = aiProblems(draft);
  const [touched, setTouched] = useState<ReadonlySet<keyof AiProblems>>(new Set());
  const [submitted, setSubmitted] = useState(false);
  const problems = shownProblems(allProblems, touched, submitted);
  const endpointError = problems.endpoint === undefined ? serverEndpoint : t(problems.endpoint);
  const touch = (field: keyof AiProblems) => {
    if (!touched.has(field)) setTouched(new Set([...touched, field]));
  };
  const changed = !sameDraft(draft, base);
  useUnsavedMark(onUnsaved, 'ai', changed);
  const local = isLocalEndpoint(draft.endpoint);
  const testPassed = passed(settings.test);
  const keyMismatch = keyForOtherHost(settings, draft);
  const set = (patch: Partial<AiDraft>) => {
    setDraft({ ...draft, ...patch });
  };

  const keep = (saved: AiSettingsResponse) => {
    client.setQueryData(keys.aiSettings, saved);
  };
  // A change here changes the status of the assistant, and can end the conversation of the Ask panel.
  const refreshAi = () => client.invalidateQueries({ predicate: (query) => query.queryKey[0] === 'ai' && query.queryKey[1] !== 'settings' });

  const saveAndTest = async () => {
    setBusy('testing');
    setError(null);
    let saved: AiSettingsResponse | undefined;
    try {
      saved = await api.updateAiSettings(settingsOf(settings, draft));
      if (draft.key.trim() !== '') saved = await api.setAiKey(draft.key.trim());
      const savedDraft = { ...draft, key: '' };
      setDraft(savedDraft);
      setBase(savedDraft);
      keep(saved);
      const test = await api.testAiProvider();
      keep({ ...saved, test });
      announce(t('settings.ai.tested', { mode: test.mode }));
    } catch (failure) {
      if (isEndpointProblem(failure)) {
        // The server says what is wrong with the address in its own words. It never repeats the address.
        const text = `${failure.problem?.detail ?? ''} ${failure.problem?.fix ?? ''}`.trim();
        setServerEndpoint(text);
        document.getElementById(ids.endpoint)?.focus();
        announce(t('settings.notSaved', { problem: text }));
      } else if (isKeyForOtherHost(failure, saved)) {
        announce(t('settings.ai.keyOtherHost'));
      } else {
        announce('');
        setError(failure);
      }
    } finally {
      setBusy(undefined);
      await refreshAi();
    }
  };

  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    if (busy !== undefined) return;
    setSubmitted(true);
    const first = AI_FIELD_ORDER.find((field) => allProblems[field] !== undefined);
    if (first !== undefined) {
      document.getElementById(ids[first])?.focus();
      const problem = allProblems[first];
      if (problem !== undefined) announce(t('settings.notSaved', { problem: t(problem) }));
      return;
    }
    void saveAndTest();
  };

  // The switch saves at once, with the saved values of the other fields.
  const switchOn = async () => {
    if (busy !== undefined) return;
    if (!settings.enabled && !testPassed) {
      announce(t('settings.ai.testFirst'));
      return;
    }
    setBusy('switching');
    setError(null);
    try {
      const saved = await api.updateAiSettings({ ...settingsOf(settings, draftOf(settings)), enabled: !settings.enabled });
      keep(saved);
      announce(t('settings.ai.switched', { enabled: String(saved.enabled) }));
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(undefined);
      await refreshAi();
    }
  };

  const removeKey = async () => {
    if (busy !== undefined) return;
    setBusy('key');
    setError(null);
    try {
      keep(await api.deleteAiKey());
      announce(t('settings.ai.keyRemoved'));
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(undefined);
      await refreshAi();
    }
  };

  const keyStore = KEY_STORE_TEXT[settings.api_key_store];
  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      <section id="ai" className="section" aria-labelledby="settings-ai">
        <div className={styles.ruleHead}>
          <h2 id="settings-ai" className="section-heading">
            {t('settings.ai')}
          </h2>
          <label className={styles.toggle}>
            <input
              id={ids.enabled}
              type="checkbox"
              checked={settings.enabled}
              aria-labelledby={`settings-ai ${ids.enabledState}`}
              aria-describedby={`${ids.enabled}-note`}
              aria-disabled={busy !== undefined || (!settings.enabled && !testPassed)}
              onChange={() => void switchOn()}
            />
            <span id={ids.enabledState} className={styles.toggleState}>
              {t('settings.ruleOn', { enabled: String(settings.enabled) })}
            </span>
          </label>
        </div>
        <p id={`${ids.enabled}-note`} className="small-note">
          {settings.enabled ? t('settings.ai.onHelp') : testPassed ? t('settings.ai.canTurnOn') : t('settings.ai.testFirst')}
        </p>

        <fieldset className={styles.fieldset}>
          <legend>{t('settings.ai.provider')}</legend>
          {(['local', 'hosted'] as const).map((kind) => (
            <label key={kind} className={styles.radio}>
              <input
                type="radio"
                name={ids.provider}
                checked={kind === 'local' ? local : !local}
                onChange={() => {
                  setServerEndpoint(undefined);
                  set({ endpoint: kind === 'local' ? LOCAL_ENDPOINT : HOSTED_ENDPOINT });
                }}
              />
              {t(kind === 'local' ? 'settings.ai.local' : 'settings.ai.hosted')}
            </label>
          ))}
          {/* Both hints keep their place, so a change of the choice moves nothing below. */}
          <div className={styles.fieldNote}>
            <p className={cx('small-note', !local && styles.hiddenNote)} aria-hidden={!local}>
              {t('settings.ai.localHelp')}
            </p>
            <p className={cx('small-note', local && styles.hiddenNote)} aria-hidden={local}>
              {t('settings.ai.hostedHelp')}
            </p>
          </div>
        </fieldset>

        <div className={styles.field}>
          <label htmlFor={ids.endpoint}>{t('settings.ai.endpoint')}</label>
          <input
            id={ids.endpoint}
            className={cx('input', 'mono', styles.fullInput)}
            type="url"
            spellCheck={false}
            autoComplete="off"
            value={draft.endpoint}
            aria-invalid={endpointError !== undefined}
            aria-describedby={endpointError === undefined ? `${ids.endpoint}-help` : `${ids.endpoint}-error`}
            onChange={(event) => {
              touch('endpoint');
              setServerEndpoint(undefined);
              set({ endpoint: event.target.value });
            }}
          />
          <EndpointNotes id={ids.endpoint} local={local} problem={endpointError} />
        </div>

        <div className={styles.field}>
          <label htmlFor={ids.model}>{t('settings.ai.model')}</label>
          <input
            id={ids.model}
            className={cx('input', 'mono', styles.fullInput)}
            type="text"
            spellCheck={false}
            autoComplete="off"
            value={draft.model}
            aria-invalid={problems.model !== undefined}
            aria-describedby={describedBy(ids.model, problems.model)}
            onChange={(event) => {
              touch('model');
              set({ model: event.target.value });
            }}
          />
          <FieldNotes id={ids.model} help={t('settings.ai.modelHelp')} problem={problems.model === undefined ? undefined : t(problems.model)} />
        </div>

        <div className={styles.field}>
          {/* A key from the environment cannot change here, so the field does not show. */}
          {settings.api_key_store === 'env' ? <p>{t('settings.ai.key')}</p> : <label htmlFor={ids.key}>{t('settings.ai.key')}</label>}
          {settings.api_key_store === 'env' ? null : (
            <input
              id={ids.key}
              className="input"
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={draft.key}
              placeholder={keyMismatch ? t('settings.ai.keyForProvider') : settings.api_key_set ? t('settings.ai.keyReplace') : undefined}
              aria-invalid={keyMismatch}
              aria-describedby={keyMismatch ? `${ids.key}-error` : `${ids.key}-help`}
              onChange={(event) => {
                set({ key: event.target.value });
              }}
            />
          )}
          <div className={styles.keyLine}>
            {/* The message about a key for another address takes the place of the help text, which keeps its height. */}
            <div className={styles.fieldNote}>
              <p id={`${ids.key}-help`} className={cx('small-note', keyMismatch && styles.hiddenNote)}>
                {keyStore === undefined ? t(local ? 'settings.ai.keyLocalHelp' : 'settings.ai.keyHelp') : t(keyStore)}
              </p>
              {/* With a stored key, the message keeps its place while hidden, so a change of the address moves nothing. */}
              {keyStored(settings) ? (
                <p id={`${ids.key}-error`} className={cx('field-error', !keyMismatch && styles.hiddenNote)} aria-hidden={!keyMismatch}>
                  {t('settings.ai.keyOtherHost')}
                </p>
              ) : null}
            </div>
            {settings.api_key_set && settings.api_key_store !== 'env' ? (
              <button type="button" className="link-button" aria-disabled={busy !== undefined} onClick={() => void removeKey()}>
                {t('settings.ai.removeKey')}
              </button>
            ) : null}
          </div>
          {settings.api_key_note === undefined ? null : <p className="small-note">{settings.api_key_note}</p>}
        </div>

        <fieldset className={styles.fieldset}>
          <legend>{t('settings.ai.share')}</legend>
          <Check
            checked={draft.shareAccountIds}
            label="settings.ai.shareAccounts"
            help="settings.ai.shareAccountsHelp"
            onChange={(checked) => {
              set({ shareAccountIds: checked });
            }}
          />
          <Check
            checked={draft.shareResourceIds}
            label="settings.ai.shareResources"
            help="settings.ai.shareResourcesHelp"
            onChange={(checked) => {
              set({ shareResourceIds: checked });
            }}
          />
        </fieldset>
        <div className={cx(styles.field, styles.wideField)}>
          <label htmlFor={ids.tags}>{t('settings.ai.tagKeys')}</label>
          <input
            id={ids.tags}
            className={cx('input', 'mono', styles.fullInput)}
            type="text"
            spellCheck={false}
            autoComplete="off"
            value={draft.tagKeys}
            aria-invalid={problems.tags !== undefined}
            aria-describedby={describedBy(ids.tags, problems.tags)}
            onChange={(event) => {
              touch('tags');
              set({ tagKeys: event.target.value });
            }}
          />
          <FieldNotes id={ids.tags} help={t('settings.ai.tagKeysHelp')} problem={problems.tags === undefined ? undefined : t(problems.tags)} />
        </div>
        <Check
          checked={draft.askBeforeNewProvider}
          label="settings.ai.askBefore"
          help="settings.ai.askBeforeHelp"
          onChange={(checked) => {
            set({ askBeforeNewProvider: checked });
          }}
        />

        {error === null ? null : <ProblemNote error={error} />}
        {/* aria-disabled, not disabled, so that a press with an invalid field says what to fix. */}
        <div className={styles.testRow}>
          <button type="submit" className="button button-primary" aria-disabled={busy !== undefined}>
            {t('settings.ai.saveAndTest')}
          </button>
          <TestResult test={settings.test} testing={busy === 'testing'} keyProblem={keyMismatch} />
        </div>

        <AiLogLine />
      </section>
    </form>
  );
}

function Check({ checked, label, help, onChange }: { checked: boolean; label: MessageId; help: MessageId; onChange: (checked: boolean) => void }) {
  const t = useT();
  const id = useId();
  return (
    <div>
      <label className={styles.radio}>
        <input
          type="checkbox"
          checked={checked}
          aria-describedby={id}
          onChange={(event) => {
            onChange(event.target.checked);
          }}
        />
        {t(label)}
      </label>
      <p id={id} className={cx('small-note', styles.checkNote)}>
        {t(help)}
      </p>
    </div>
  );
}

// The help of the address follows the choice of local or hosted. Both helps and the error share one place, so the
// fields below do not move.
function EndpointNotes({ id, local, problem }: { id: string; local: boolean; problem: string | undefined }) {
  const t = useT();
  return (
    <div className={styles.fieldNote}>
      <p id={local ? `${id}-help` : undefined} className={cx('small-note', (!local || problem !== undefined) && styles.hiddenNote)} aria-hidden={!local}>
        {t('settings.ai.endpointHelp')}
      </p>
      <p id={local ? undefined : `${id}-help`} className={cx('small-note', (local || problem !== undefined) && styles.hiddenNote)} aria-hidden={local}>
        {t('settings.ai.endpointHostedHelp')}
      </p>
      {problem === undefined ? null : (
        <p id={`${id}-error`} className="field-error">
          {problem}
        </p>
      )}
    </div>
  );
}

// The mode, the test date, and the reason for each failed step. The place keeps its lines while a test runs.
function TestResult({ test, testing, keyProblem }: { test: AiModelTest | undefined; testing: boolean; keyProblem: boolean }) {
  const t = useT();
  const format = useFormat();
  if (testing) {
    return (
      <div className={styles.testResult} role="status">
        <p>{t('settings.ai.testingNote')}</p>
        <p className="small-note">{t('settings.ai.testingTime')}</p>
      </div>
    );
  }
  if (test === undefined) {
    return (
      <div className={styles.testResult}>
        <p className="small-note">{t(keyProblem ? 'settings.ai.testKeyFirst' : 'settings.ai.notTested')}</p>
      </div>
    );
  }
  // A failed test says why in the words of the server, for example that the endpoint does not answer or the key is wrong.
  // A guided model failed only the tool test, which is expected, so its reason stays out of the way.
  const failure = test.mode === 'not_available' ? [test.json_test, test.tool_test].find((step) => !step.passed && step.reason !== undefined) : undefined;
  // The key field already says that the key is for another address, so the result does not say it again.
  if (keyProblem && test.mode === 'not_available') {
    return (
      <div className={styles.testResult}>
        <p>
          <strong>{t('settings.ai.mode', { mode: test.mode })}</strong> {t('settings.ai.testKeyFirst')}
        </p>
        <p className="small-note">{t('settings.ai.testedAt', { date: format.instant(test.tested_at) })}</p>
      </div>
    );
  }
  return (
    <div className={styles.testResult}>
      {failure === undefined ? (
        <p>
          <strong>{t('settings.ai.mode', { mode: test.mode })}</strong> {t('settings.ai.modeHelp', { mode: test.mode })}
        </p>
      ) : (
        <p>
          <strong>{t('settings.ai.mode', { mode: test.mode })}</strong> {failure.reason}
        </p>
      )}
      {failure?.fix === undefined ? null : <p className="small-note">{failure.fix}</p>}
      <p className="small-note">{t('settings.ai.testedAt', { date: format.instant(test.tested_at) })}</p>
    </div>
  );
}

// The AI log keeps every question and report paragraph. "Delete AI log" deletes at once and offers to undo it, like the
// delete of a report.
function AiLogLine() {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const announce = useAnnounce();
  const log = useAiLog();
  const heading = useRef<HTMLHeadingElement>(null);
  const [busy, setBusy] = useState(false);
  const [deleted, setDeleted] = useState(false);
  const [failedRestores, setFailedRestores] = useState(0);
  const [error, setError] = useState<unknown>(null);
  // The delete and the end of the undo message remove the control that had focus, so focus then goes to the heading.
  const focusAfterChange = useFocusAfterChange(deleted);
  const count = log.data?.count ?? 0;

  const remove = async () => {
    if (busy || count === 0) return;
    setBusy(true);
    setError(null);
    try {
      await api.deleteAiLog();
      // The line waits only for the log. The conversations and the status load in the background.
      await client.invalidateQueries({ queryKey: keys.aiLog });
      void client.invalidateQueries({ predicate: (query) => query.queryKey[0] === 'ai' && query.queryKey[1] !== 'log' });
      setDeleted(true);
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  const end = () => {
    focusAfterChange(() => heading.current);
    setDeleted(false);
  };

  const restore = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      client.setQueryData(keys.aiLog, await api.restoreAiLog());
      void client.invalidateQueries({ predicate: (query) => query.queryKey[0] === 'ai' && query.queryKey[1] !== 'log' });
      end();
      announce(t('settings.ai.logRestored'));
    } catch (failure) {
      // The undo message stays, so the user can try again.
      setError(failure);
      setFailedRestores((value) => value + 1);
    } finally {
      setBusy(false);
    }
  };

  const size = log.data === undefined ? undefined : sizeParts(log.data.size_bytes);
  return (
    <div className={styles.logLine}>
      <h3 ref={heading} className={styles.ruleName} tabIndex={-1}>
        {t('settings.ai.log')}
      </h3>
      <QueryStatus query={log} />
      {log.data === undefined || size === undefined ? null : (
        <p>{t('settings.ai.logSize', { count: log.data.count, size: format.decimal(size.value), unit: size.unit })}</p>
      )}
      <div className="actions">
        <AppLink href={AI_LOG_PATH} className="button">
          {t('settings.ai.viewLog')}
        </AppLink>
        <button type="button" className="button" aria-disabled={count === 0 || busy} onClick={() => void remove()}>
          {t('settings.ai.deleteLog')}
        </button>
      </div>
      {error === null ? null : <ProblemNote error={error} />}
      {deleted ? (
        <UndoMessage attempt={failedRestores} message={t('settings.ai.logDeleted')} onUndo={() => void restore()} onTimeout={end} />
      ) : null}
    </div>
  );
}

import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useDeferredValue, useEffect, useId, useRef, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, usePatterns } from '../../api/queries.ts';
import type { AliasSource, IdentityPattern, Job } from '../../api/types.ts';
import { describedBy } from '../../components/describedBy.ts';
import { Drawer } from '../../components/Drawer.tsx';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import styles from './ResourceMatching.module.css';

const SOURCES: readonly AliasSource[] = ['metrics', 'inventory'];

// Each text of a pattern has exactly one "*" (section 5.1.10).
function hasOneStar(text: string): boolean {
  return text.split('*').length === 2;
}

// Why the API would reject the pattern, as it checks it (section 8.2).
type DraftProblem = 'star' | 'same' | 'duplicate';

function draftProblem(draft: IdentityPattern, list: readonly IdentityPattern[]): DraftProblem | undefined {
  if (!hasOneStar(draft.from) || !hasOneStar(draft.to)) return 'star';
  if (draft.from === draft.to) return 'same';
  if (list.some((item) => item.source === draft.source && item.from === draft.from && item.to === draft.to)) return 'duplicate';
  return undefined;
}

// A deleted pattern and its place in the list, so that "Undo" puts it back.
interface Deleted {
  id: number;
  pattern: IdentityPattern;
  index: number;
}

interface PatternPanelProps {
  onClose: () => void;
  // Gets the analysis run that the change started.
  onSaved: (job: Job | undefined) => Promise<void>;
}

// "Add a pattern" opens this panel: the source, the two texts, a preview of the links, and the list of patterns
// with "Delete" for each one (section 13.5.9).
export function PatternPanel({ onClose, onSaved }: PatternPanelProps) {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const patterns = usePatterns();
  const ids = { source: useId(), from: useId(), to: useId() };
  const [source, setSource] = useState<AliasSource>('metrics');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [showErrors, setShowErrors] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const formId = useId();
  const draft: IdentityPattern = { source, from: from.trim(), to: to.trim() };
  const list = patterns.data?.patterns ?? [];
  const problem = draftProblem(draft, list);
  const fromProblem = hasOneStar(draft.from) ? undefined : t('resources.pattern.star');
  let toProblem = hasOneStar(draft.to) ? undefined : t('resources.pattern.star');
  if (problem === 'same') toProblem = t('resources.pattern.same');
  if (problem === 'duplicate') toProblem = t('resources.pattern.duplicate');
  const valid = problem === undefined;
  // Each delete has its own undo message. "Undo" ends the newest one, and the one before it shows again.
  const [deleted, setDeleted] = useState<readonly Deleted[]>([]);
  const undo = deleted.at(-1);
  const nextUndoId = useRef(0);
  const undoing = useRef(false);
  const [failedUndos, setFailedUndos] = useState(0);
  // The end of the undo message removes its button. Focus then goes to the first Delete button, or to the name pattern.
  const listRef = useRef<HTMLOListElement>(null);
  const focusAfterUndo = useFocusAfterChange(undo);
  const focusList = () => listRef.current?.querySelector('button') ?? document.getElementById(ids.from);

  // The drawer puts the focus on its first control, the Close button. The form starts at its first field instead.
  useEffect(() => {
    document.getElementById(ids.source)?.focus();
  }, [ids.source]);

  const replace = async (next: IdentityPattern[], message: string): Promise<boolean> => {
    setSaving(true);
    setError(null);
    try {
      const { patterns: saved, job } = await api.updatePatterns(next);
      client.setQueryData(keys.patterns, { patterns: saved });
      await onSaved(job);
      announce(message);
      return true;
    } catch (failure) {
      setError(failure);
      return false;
    } finally {
      setSaving(false);
    }
  };

  const add = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (saving) return;
    if (!valid) {
      setShowErrors(true);
      document.getElementById(fromProblem === undefined ? ids.to : ids.from)?.focus();
      return;
    }
    if (await replace([...list, draft], t('resources.pattern.added'))) {
      setDeleted([]);
      setFrom('');
      setTo('');
      setShowErrors(false);
      document.getElementById(ids.from)?.focus();
    }
  };

  const remove = async (index: number) => {
    const pattern = list[index];
    if (saving || pattern === undefined) return;
    if (await replace(list.filter((_, at) => at !== index), t('resources.pattern.deleted'))) {
      nextUndoId.current += 1;
      setDeleted((items) => [...items, { id: nextUndoId.current, pattern, index }]);
    }
  };

  // An undo in progress ignores more clicks. A failed undo keeps its message and starts its time again.
  const restore = async (item: Deleted) => {
    if (saving || undoing.current) return;
    undoing.current = true;
    const next = [...list];
    next.splice(item.index, 0, item.pattern);
    // An earlier undo message shows again instead, and the two never show together.
    if (await replace(next, deleted.length === 1 ? t('resources.undone') : '')) {
      focusAfterUndo(focusList);
      setDeleted((items) => items.filter((other) => other !== item));
    } else {
      setFailedUndos((count) => count + 1);
    }
    undoing.current = false;
  };

  return (
    <Drawer
      title={t('resources.addPattern')}
      onClose={onClose}
      // The footer keeps "Add pattern" in view when the list of patterns is long.
      footer={
        <button type="submit" form={formId} className="button button-primary" aria-disabled={saving}>
          {t('resources.pattern.add')}
        </button>
      }
    >
      <form id={formId} className={styles.patternForm} onSubmit={(event) => void add(event)} noValidate>
        <div className={styles.field}>
          <label htmlFor={ids.source}>{t('resources.source')}</label>
          <select
            id={ids.source}
            className="select"
            value={source}
            onChange={(event) => {
              setSource(event.target.value === 'inventory' ? 'inventory' : 'metrics');
            }}
          >
            {SOURCES.map((item) => (
              <option key={item} value={item}>
                {t('resources.sourceName', { source: item })}
              </option>
            ))}
          </select>
        </div>
        <PatternField id={ids.from} label={t('resources.pattern.from')} help={t('resources.pattern.fromHelp')} value={from} problem={showErrors ? fromProblem : undefined} onChange={setFrom} />
        <PatternField id={ids.to} label={t('resources.pattern.to')} help={t('resources.pattern.toHelp')} value={to} problem={showErrors ? toProblem : undefined} onChange={setTo} />
        <Preview pattern={valid ? draft : undefined} problem={draft.from === '' || draft.to === '' ? undefined : problem} />
        {error === null ? null : <ProblemNote error={error} />}
      </form>
      <section className={styles.patternList} aria-labelledby="patterns-heading">
        <h3 id="patterns-heading" className={styles.subheading}>
          {t('resources.pattern.list')}
        </h3>
        <QueryStatus query={patterns} />
        {patterns.data !== undefined && list.length === 0 ? <p>{t('resources.pattern.none')}</p> : null}
        <ol ref={listRef} className={styles.patterns}>
          {list.map((pattern, index) => (
            <li key={`${pattern.source}:${pattern.from}:${pattern.to}`}>
              <span className={styles.patternText}>
                {t('resources.sourceName', { source: pattern.source })}: <span className="mono">{pattern.from}</span> →{' '}
                <span className="mono">{pattern.to}</span>
              </span>
              <button
                type="button"
                className="link-button"
                aria-disabled={saving}
                aria-label={t('resources.pattern.deleteLabel', { from: pattern.from, to: pattern.to })}
                onClick={() => void remove(index)}
              >
                {t('common.delete')}
              </button>
            </li>
          ))}
        </ol>
      </section>
      {undo === undefined ? null : (
        <UndoMessage
          key={undo.id}
          message={t('resources.pattern.deleted')}
          attempt={failedUndos}
          onUndo={() => void restore(undo)}
          onTimeout={() => {
            focusAfterUndo(focusList);
            setDeleted([]);
          }}
        />
      )}
    </Drawer>
  );
}

interface PatternFieldProps {
  id: string;
  label: string;
  help: string;
  value: string;
  problem: string | undefined;
  onChange: (value: string) => void;
}

// The error takes the place of the help text, so the fields below do not move.
function PatternField({ id, label, help, value, problem, onChange }: PatternFieldProps) {
  return (
    <div className={styles.field}>
      <label htmlFor={id}>{label}</label>
      <input
        id={id}
        className="input mono"
        type="text"
        value={value}
        aria-invalid={problem !== undefined}
        aria-describedby={describedBy(id, problem)}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      />
      <FieldNotes id={id} help={help} problem={problem} />
    </div>
  );
}

const PREVIEW_PROBLEMS = { star: 'resources.pattern.previewStar', same: 'resources.pattern.previewSame', duplicate: 'resources.pattern.previewDuplicate' } as const;

// "This links 4 resources" and the aliases with their billing resources. It waits until both texts are valid, and
// until then it says what is wrong.
function Preview({ pattern, problem }: { pattern: IdentityPattern | undefined; problem: DraftProblem | undefined }) {
  const t = useT();
  const deferred = useDeferredValue(pattern);
  // The previous preview stays while the next one loads, so the panel does not flash at each key.
  const preview = useQuery({
    queryKey: keys.patternPreview(deferred),
    queryFn: () => {
      if (deferred === undefined) throw new Error('The pattern preview ran before the pattern was valid.');
      return api.previewPattern(deferred);
    },
    enabled: deferred !== undefined,
    placeholderData: keepPreviousData,
  });
  if (pattern === undefined) return <p className="small-note">{t(problem === undefined ? 'resources.pattern.previewWaits' : PREVIEW_PROBLEMS[problem])}</p>;
  if (deferred === undefined) return <p className="small-note">{t('common.loading')}</p>;
  if (preview.isError) return <ProblemNote error={preview.error} />;
  if (preview.data === undefined) return <p className="small-note">{t('common.loading')}</p>;
  const links = preview.data.links;
  return (
    <div className={styles.preview} aria-live="polite">
      <p>{t('resources.pattern.preview', { count: links.length })}</p>
      {preview.data.manual_decisions === 0 ? null : <p className="small-note">{t('resources.pattern.kept', { count: preview.data.manual_decisions })}</p>}
      {links.length === 0 ? null : (
        <ul className={styles.previewList}>
          {links.map((link) => (
            <li key={link.alias} className="mono">
              {link.alias} → {link.billing_resource_id}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

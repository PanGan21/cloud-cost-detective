import { useEffect, useId, useRef, useState, type DragEvent, type SyntheticEvent } from 'react';
import { useWorkspace } from '../api/queries.ts';
import { useT } from '../i18n/t.ts';
import { hasFiles } from './dragFiles.ts';
import { ACCEPTED_EXTENSIONS, type StartState } from '../state/useStartImport.ts';
import styles from './ImportStart.module.css';
import { ProblemNote } from './ProblemNote.tsx';
import { ProgressBar } from './ProgressBar.tsx';
import { cx } from './cx.ts';

// The drop area and the file button. A drop here does not also reach the page-wide drop handler.
export function FileDrop({ onFile }: { onFile: (file: File) => void }) {
  const t = useT();
  const inputId = useId();
  const [over, setOver] = useState(false);
  const drop = (event: DragEvent<HTMLDivElement>) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    event.stopPropagation();
    setOver(false);
    const file = event.dataTransfer.files[0];
    if (file !== undefined) onFile(file);
  };
  return (
    <div
      className={cx(styles.drop, over && styles.over)}
      onDragOver={(event) => {
        if (!hasFiles(event)) return;
        event.preventDefault();
        event.stopPropagation();
        setOver(true);
      }}
      onDragLeave={() => {
        setOver(false);
      }}
      onDrop={drop}
    >
      <p>{t('start.dropHere')}</p>
      {/* The hidden input comes first, so that its focus can show on the visible button next to it. */}
      <input
        id={inputId}
        className={cx('sr-only', styles.fileInput)}
        type="file"
        accept={ACCEPTED_EXTENSIONS.join(',')}
        onChange={(event) => {
          const file = event.target.files?.[0];
          if (file !== undefined) onFile(file);
          event.target.value = '';
        }}
      />
      <label htmlFor={inputId} className="button">
        {t('start.chooseFile')}
      </label>
    </div>
  );
}

export function PathForm({ onPath }: { onPath: (path: string) => void }) {
  const t = useT();
  // The example is a path in the home folder of the server, so that it has the form of the paths of its system.
  const example = useWorkspace().data?.path_example;
  const inputId = useId();
  const [path, setPath] = useState('');
  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    const trimmed = path.trim();
    if (trimmed !== '') onPath(trimmed);
  };
  return (
    <form className={styles.pathForm} onSubmit={submit}>
      <label htmlFor={inputId}>{t('start.pathLabel')}</label>
      <div className={styles.pathRow}>
        <input
          id={inputId}
          className={cx('input', 'mono', styles.pathInput)}
          value={path}
          placeholder={example ?? t('start.pathPlaceholder')}
          onChange={(event) => {
            setPath(event.target.value);
          }}
        />
        <button type="submit" className="button" disabled={path.trim() === ''}>
          {t('start.pathSubmit')}
        </button>
      </div>
    </form>
  );
}

// The upload or the file control can take the focus with it. Then the error gets the focus, so a screen reader reads it.
function StartError({ error }: { error: unknown }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const active = document.activeElement;
    if (active === null || active === document.body) ref.current?.focus();
  }, [error]);
  return (
    <div ref={ref} tabIndex={-1}>
      <ProblemNote error={error} />
    </div>
  );
}

export function StartStatus({ state }: { state: StartState }) {
  const t = useT();
  if (state.status === 'idle') return null;
  if (state.status === 'error') return <StartError error={state.error} />;
  const text =
    state.fraction === null
      ? t('start.reading', { name: state.name })
      : t('start.uploading', { name: state.name, progress: Math.round(state.fraction * 100) });
  return (
    <div className={styles.status}>
      <ProgressBar percent={state.fraction === null ? 0 : state.fraction * 100} label={text} />
      <p>{text}</p>
    </div>
  );
}

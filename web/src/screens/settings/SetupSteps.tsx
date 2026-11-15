import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys } from '../../api/queries.ts';
import type { Connector } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import styles from './Settings.module.css';

// The steps change while the user types, so a short pause comes before each request.
const TYPING_PAUSE_MS = 300;
const COPIED_MS = 2000;

interface SetupStepsProps {
  connector: Connector;
  // The config of the fields as the panel would save it.
  config: Record<string, unknown>;
}

// "How to create the export", or "How to give access" for a quick start (section 5.12.9). It starts closed. Open, it
// shows the steps for the current fields. The tool never does these steps, so the section has no button that changes
// the cloud account.
export function SetupSteps({ connector, config }: SetupStepsProps) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const configText = useSettled(JSON.stringify(config));
  const setup = useQuery({
    queryKey: [...keys.connectors, connector.id, 'setup', configText],
    // A value that is not valid, for example while the user types, gets a placeholder, and the answer names the field.
    // Thus the panel shows no error before a save.
    queryFn: () => api.connectorSetup(connector.id, JSON.parse(configText) as Record<string, unknown>),
    enabled: open,
    // The old steps stay until the new steps arrive, so the panel does not jump while the user types.
    placeholderData: keepPreviousData,
  });
  return (
    <details
      className={styles.setup}
      open={open}
      onToggle={(event) => {
        setOpen(event.currentTarget.open);
      }}
    >
      <summary>{t(connector.group === 'quick_start' ? 'connections.setup.access' : 'connections.setup.export')}</summary>
      {open ? (
        <div className={styles.setupBody}>
          {setup.data === undefined ? <QueryStatus query={setup} /> : null}
          {setup.data === undefined ? null : (
            <>
              {setup.data.invalid.length === 0 ? null : (
                <div className="small-note">
                  <p>{t('connections.setup.placeholders')}</p>
                  <ul className={styles.invalidList}>
                    {setup.data.invalid.map((item) => (
                      <li key={item.field}>{item.message}</li>
                    ))}
                  </ul>
                </div>
              )}
              <ol className={styles.setupSteps}>
                {setup.data.steps.map((step, index) => (
                  <li key={index}>
                    <p>{step.text}</p>
                    {step.copy === undefined || step.copy === '' ? null : (
                      <CopyText text={step.copy} label={t('connections.setup.copyStep', { number: index + 1 })} />
                    )}
                  </li>
                ))}
              </ol>
              {setup.data.files.map((file) => (
                <div key={file.name} className={styles.setupFile}>
                  <h3 className={cx('mono', styles.fileName)}>{file.name}</h3>
                  <CopyText text={file.text} label={t('connections.setup.copyFile', { file: file.name })} />
                </div>
              ))}
            </>
          )}
          <p className="small-note">{t('connections.setup.never')}</p>
        </div>
      ) : null}
    </details>
  );
}

// The value after the user stops typing for a short time.
function useSettled(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSettled(value);
    }, TYPING_PAUSE_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [value]);
  return settled;
}

// A command or a policy with "Copy". "Copy" changes to "Copied" for 2 seconds.
function CopyText({ text, label }: { text: string; label: string }) {
  const t = useT();
  const announce = useAnnounce();
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (!copied) return undefined;
    const timer = window.setTimeout(() => {
      setCopied(false);
    }, COPIED_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [copied]);
  const copy = async () => {
    setError(null);
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      announce(t('connections.setup.copiedText'));
    } catch (failure) {
      setError(failure);
    }
  };
  return (
    <div className={styles.copyText}>
      <pre className={cx(styles.policyText, styles.codeText)} tabIndex={0} aria-label={label}>
        {text.split(/(\s+)/).map((part, index) => (part === '' || /^\s/.test(part) ? part : <span key={index} className={styles.codeWord}>{part}</span>))}
      </pre>
      <div>
        <button type="button" className={cx('button', styles.copyButton)} aria-label={copied ? undefined : label} onClick={() => void copy()}>
          {t(copied ? 'connections.setup.copied' : 'connections.copy')}
        </button>
      </div>
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}

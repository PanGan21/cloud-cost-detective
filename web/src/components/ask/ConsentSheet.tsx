import { useState } from 'react';
import type { AiPreview } from '../../api/types.ts';
import { useT } from '../../i18n/t.ts';
import { Dialog } from '../Dialog.tsx';
import styles from './AskPanel.module.css';

// The server lists the question as its first line. The sheet shows the question itself in that line, once.
const QUESTION_LINE = 'The question';

function sendLines(preview: AiPreview, question: string): string[] {
  const others = preview.sends.filter((line) => line !== QUESTION_LINE);
  return [question, ...others];
}

// Before the first question to a new hosted endpoint, the sheet shows what the question sends and what it does not
// send (section 5.8.3). In guided mode, "Show full data" shows the exact evidence. In tool mode, it lists the tools.
export function ConsentSheet({ preview, onSend, onCancel }: { preview: AiPreview; onSend: () => void; onCancel: () => void }) {
  const t = useT();
  const [full, setFull] = useState(false);
  const guided = preview.evidence !== undefined && preview.evidence !== '';
  return (
    <Dialog
      title={t('ask.consent.title')}
      onClose={onCancel}
      actions={
        <>
          <button type="button" className="button" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button type="button" className="button button-primary" onClick={onSend}>
            {t('ask.consent.send')}
          </button>
        </>
      }
    >
      <p>{t('ask.consent.intro', { host: preview.endpoint_host })}</p>
      <ul className={styles.consentList}>
        {sendLines(preview, t('ask.consent.question', { question: preview.question })).map((line) => (
          <li key={line} className={styles.consentQuestion}>
            {line}
          </li>
        ))}
      </ul>
      {preview.not_sent.length === 0 ? null : (
        <>
          <p>{t('ask.consent.notSent')}</p>
          <ul className={styles.consentList}>
            {preview.not_sent.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        </>
      )}
      {guided || preview.tools.length > 0 ? (
        <div>
          <button
            type="button"
            className="link-button"
            aria-expanded={full}
            onClick={() => {
              setFull(!full);
            }}
          >
            {t(full ? 'ask.consent.hideFull' : 'ask.consent.showFull')}
          </button>
        </div>
      ) : null}
      {!full ? null : guided ? (
        <>
          <p>{t('ask.consent.bundle')}</p>
          <pre className={styles.bundle} tabIndex={0}>
            {preview.evidence}
          </pre>
        </>
      ) : (
        <>
          <p>{t('ask.consent.tools')}</p>
          <ul className={styles.consentList}>
            {preview.tools.map((tool) => (
              <li key={tool.name}>{t('ask.consent.tool', { tool: tool.label, sends: tool.sends })}</li>
            ))}
          </ul>
        </>
      )}
      <p className="small-note">{t('ask.consent.later')}</p>
    </Dialog>
  );
}

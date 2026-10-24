import type { MessageId } from '../i18n/messages.ts';
import { useT } from '../i18n/t.ts';
import { Dialog } from './Dialog.tsx';
import styles from './ShortcutsDialog.module.css';

const SHORTCUTS: readonly { keys: string; action: MessageId }[] = [
  { keys: '/', action: 'shortcuts.sentence' },
  { keys: 'g o', action: 'shortcuts.overview' },
  { keys: 'g e', action: 'shortcuts.explore' },
  { keys: 'g f', action: 'shortcuts.findings' },
  { keys: 'g r', action: 'shortcuts.reports' },
  { keys: 'g d', action: 'shortcuts.data' },
  { keys: 'j / k', action: 'shortcuts.rows' },
  { keys: 'Enter', action: 'shortcuts.open' },
  { keys: 'a', action: 'shortcuts.ask' },
  { keys: '?', action: 'shortcuts.help' },
];

export function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  return (
    <Dialog
      title={t('shortcuts.title')}
      onClose={onClose}
      actions={
        <button type="button" className="button" onClick={onClose}>
          {t('common.close')}
        </button>
      }
    >
      <table className="ledger">
        <tbody>
          {SHORTCUTS.map((shortcut) => (
            <tr key={shortcut.keys}>
              <td>
                <kbd className={styles.key}>{shortcut.keys}</kbd>
              </td>
              <td>{t(shortcut.action)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Dialog>
  );
}

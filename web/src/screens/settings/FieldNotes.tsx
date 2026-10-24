import { cx } from '../../components/cx.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import styles from './Settings.module.css';

// The help text of a field, or its error in the same place. The place keeps the height of both, so the fields below
// do not move.
export function FieldNotes({ id, help, problem }: { id: string; help: string; problem: MessageId | undefined }) {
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

import { cx } from './cx.ts';
import styles from './FieldNotes.module.css';

// The help text of a field, or its error in the same place. The place keeps the height of both, so the fields below
// do not move.
export function FieldNotes({ id, help, problem }: { id: string; help: string; problem: string | undefined }) {
  return (
    <div className={styles.fieldNote}>
      <p id={`${id}-help`} className={cx('small-note', problem !== undefined && styles.hiddenNote)}>
        {help}
      </p>
      {problem === undefined ? null : (
        <p id={`${id}-error`} className="field-error">
          {problem}
        </p>
      )}
    </div>
  );
}

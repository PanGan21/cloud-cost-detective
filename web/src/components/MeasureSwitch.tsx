import { useId } from 'react';
import type { Measure } from '../api/types.ts';
import { MEASURE_HELP, MEASURE_LABELS } from '../i18n/labels.ts';
import { useT } from '../i18n/t.ts';
import { MEASURES } from '../state/exploreQuery.ts';
import styles from './MeasureSwitch.module.css';

// The three measures side by side, with the help text of the selected one (section 13.3.2).
// The switch has a fixed width, so a choice never moves the controls around it.
export function MeasureSwitch({ value, onChange, effectiveMissing }: { value: Measure; onChange: (measure: Measure) => void; effectiveMissing: boolean }) {
  const t = useT();
  const name = useId();
  return (
    <fieldset className={styles.measure}>
      <legend className="sr-only">{t('measure.label')}</legend>
      <div className={styles.options}>
        {MEASURES.map((measure) => (
          <label key={measure} className={styles.option}>
            <input
              type="radio"
              className="sr-only"
              name={name}
              value={measure}
              checked={measure === value}
              onChange={() => {
                onChange(measure);
              }}
            />
            {t(MEASURE_LABELS[measure])}
          </label>
        ))}
      </div>
      <p className={styles.help}>
        {t(MEASURE_HELP[value])}
        {effectiveMissing && value === 'effective' ? ` ${t('measure.effectiveMissing')}` : null}
      </p>
    </fieldset>
  );
}

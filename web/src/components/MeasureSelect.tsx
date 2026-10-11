import { useId } from 'react';
import type { Measure } from '../api/types.ts';
import { MEASURE_HELP, MEASURE_LABELS } from '../i18n/labels.ts';
import { useT } from '../i18n/t.ts';
import { MEASURES } from '../state/exploreQuery.ts';

// The measure selector with the one-line help text of the selected measure (section 13.3.2).
export function MeasureSelect({ value, onChange, effectiveMissing }: { value: Measure; onChange: (measure: Measure) => void; effectiveMissing: boolean }) {
  const t = useT();
  const id = useId();
  return (
    <div>
      <label htmlFor={id} className="sr-only">
        {t('measure.label')}
      </label>
      <select
        id={id}
        className="select"
        value={value}
        onChange={(event) => {
          onChange(MEASURES.find((measure) => measure === event.target.value) ?? 'effective');
        }}
      >
        {MEASURES.map((measure) => (
          <option key={measure} value={measure}>
            {t(MEASURE_LABELS[measure])}
          </option>
        ))}
      </select>
      <p className="small-note">{t(MEASURE_HELP[value])}</p>
      {effectiveMissing && value === 'effective' ? <p className="small-note">{t('measure.effectiveMissing')}</p> : null}
    </div>
  );
}

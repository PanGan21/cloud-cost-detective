import { useEffect, useId, useRef, useState, type SyntheticEvent } from 'react';
import type { CostKind, Coverage, Grain, Period } from '../../api/types.ts';
import { monthsBetween } from '../../format/dates.ts';
import { useFormat } from '../../format/useFormat.ts';
import { MeasureSwitch } from '../../components/MeasureSwitch.tsx';
import { dimensionName, filterText } from '../../i18n/labels.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { FIXED_DIMENSIONS, MAIN_DIMENSIONS, tagDimension } from '../../state/dimensions.ts';
import { GRAINS, type ExploreQuery, type QueryFilter } from '../../state/exploreQuery.ts';
import { COMPARISONS, isComparison, isPeriodPreset, monthToken, parseRange, PERIOD_PRESETS, rangeToken, resolveComparison } from '../../state/periods.ts';
import { SENTENCE_START_ID, takeSentenceFocusRequest } from '../../state/shortcuts.ts';
import { AddFilter } from './AddFilter.tsx';
import styles from './Explore.module.css';
import { cx } from '../../components/cx.ts';

const CUSTOM = 'custom';
// A custom range with wide day and month names. The period and comparison selects keep room for it.
const WIDE_RANGE: Period = { from: '2026-09-30', to: '2026-12-31' };

const PRESET_LABELS: Record<(typeof PERIOD_PRESETS)[number], MessageId> = {
  'last-7-days': 'explore.period.last7',
  'last-30-days': 'explore.period.last30',
  'last-90-days': 'explore.period.last90',
  'this-month': 'explore.period.thisMonth',
  'last-month': 'explore.period.lastMonth',
};

const COMPARISON_LABELS: Record<(typeof COMPARISONS)[number], MessageId> = {
  none: 'explore.compare.none',
  previous: 'explore.compare.previous',
  'last-year': 'explore.compare.lastYear',
};

const COST_KIND_WORDS: Record<CostKind, MessageId> = {
  actual: 'explore.costKind.actual',
  estimated: 'explore.costKind.estimated',
  allocated: 'explore.costKind.allocated',
};

const GRAIN_LABELS: Record<Grain, MessageId> = { day: 'explore.grain.day', week: 'explore.grain.week', month: 'explore.grain.month' };

interface QuerySentenceProps {
  query: ExploreQuery;
  coverage: Coverage;
  period: Period | undefined;
  onChange: (query: ExploreQuery) => void;
}

// The Explore question as an English sentence with editable parts (section 13.5.4).
export function QuerySentence({ query, coverage, period, onChange }: QuerySentenceProps) {
  const t = useT();
  const format = useFormat();
  const ids = { period: useId(), grain: useId(), compare: useId() };
  const [customFor, setCustomFor] = useState<'period' | 'compare' | null>(null);
  const line = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (takeSentenceFocusRequest()) document.getElementById(SENTENCE_START_ID)?.focus();
  }, []);

  const months =
    coverage.first_date === undefined || coverage.data_end_date === undefined
      ? []
      : monthsBetween(coverage.first_date, coverage.data_end_date);
  const customPeriod = parseRange(query.period);
  const customCompare = parseRange(query.compare);
  const set = (patch: Partial<ExploreQuery>) => {
    onChange({ ...query, ...patch });
  };
  // The removed chip takes its focused button away, so focus moves to the next chip or to "+ add filter".
  const removeChip = (button: HTMLElement, patch: Partial<ExploreQuery>) => {
    const buttons = [...(line.current?.querySelectorAll<HTMLElement>('[data-chip-remove]') ?? [])];
    const next = buttons[buttons.indexOf(button) + 1] ?? line.current?.querySelector<HTMLElement>('summary');
    next?.focus();
    set(patch);
  };

  return (
    <div className={styles.sentence}>
      <MeasureSwitch
        value={query.measure}
        onChange={(measure) => {
          set({ measure });
        }}
        effectiveMissing={coverage.effective_cost_missing}
      />
      <div ref={line} className={styles.sentenceLine}>
        <span>{t('explore.show')}</span>
        <label htmlFor={SENTENCE_START_ID}>{t('explore.by')}</label>
        <select
          id={SENTENCE_START_ID}
          className={cx('select', styles.word)}
          value={query.by}
          onChange={(event) => {
            set({ by: event.target.value });
          }}
        >
          {MAIN_DIMENSIONS.map((dimension) => (
            <option key={dimension} value={dimension}>
              {dimensionName(dimension, t)}
            </option>
          ))}
          <optgroup label={t('explore.moreDimensions')}>
            {FIXED_DIMENSIONS.filter((dimension) => !MAIN_DIMENSIONS.includes(dimension)).map((dimension) => (
              <option key={dimension} value={dimension}>
                {dimensionName(dimension, t)}
              </option>
            ))}
            {coverage.tag_keys.map((key) => (
              <option key={key} value={tagDimension(key)}>
                {dimensionName(tagDimension(key), t)}
              </option>
            ))}
          </optgroup>
        </select>
        <label htmlFor={ids.period}>{t('explore.for')}</label>
        <span className={styles.wordFrame}>
          <select
            id={ids.period}
            className={cx('select', styles.word)}
            value={query.period}
            onChange={(event) => {
              if (event.target.value === CUSTOM) setCustomFor('period');
              else set({ period: event.target.value });
            }}
          >
            {PERIOD_PRESETS.map((preset) => (
              <option key={preset} value={preset}>
                {t(PRESET_LABELS[preset])}
              </option>
            ))}
            {months.map((month) => (
              <option key={month.from} value={monthToken(month)}>
                {format.monthYear(month.from)}
              </option>
            ))}
            {customPeriod === undefined ? null : <option value={query.period}>{format.period(customPeriod)}</option>}
            {!isPeriodPreset(query.period) && customPeriod === undefined && !months.some((month) => monthToken(month) === query.period) ? (
              <option value={query.period}>{period === undefined ? query.period : format.period(period)}</option>
            ) : null}
            <option value={CUSTOM}>{t('explore.custom')}</option>
          </select>
          <RangeSizer />
        </span>
        <label htmlFor={ids.grain}>{t('explore.per')}</label>
        <select
          id={ids.grain}
          className={cx('select', styles.word)}
          value={query.grain}
          onChange={(event) => {
            set({ grain: GRAINS.find((grain) => grain === event.target.value) ?? query.grain });
          }}
        >
          {GRAINS.map((grain) => (
            <option key={grain} value={grain}>
              {t(GRAIN_LABELS[grain])}
            </option>
          ))}
        </select>
        <label htmlFor={ids.compare}>{t('explore.comparedWith')}</label>
        <span className={styles.wordFrame}>
          <select
            id={ids.compare}
            className={cx('select', styles.word)}
            value={query.compare}
            onChange={(event) => {
              if (event.target.value === CUSTOM) setCustomFor('compare');
              else set({ compare: event.target.value });
            }}
          >
            {COMPARISONS.map((comparison) => (
              <option key={comparison} value={comparison}>
                {t(COMPARISON_LABELS[comparison])}
              </option>
            ))}
            {customCompare === undefined || isComparison(query.compare) ? null : (
              <option value={query.compare}>{format.period(customCompare)}</option>
            )}
            <option value={CUSTOM}>{t('explore.custom')}</option>
          </select>
          <RangeSizer />
        </span>
        <span>{t('explore.where')}</span>
        {query.filters.map((filter) => (
          <FilterChip
            key={filter.dimension}
            filter={filter}
            onRemove={(button) => {
              removeChip(button, { filters: query.filters.filter((item) => item.dimension !== filter.dimension) });
            }}
          />
        ))}
        {query.costKinds.length === 0 ? null : (
          <Chip
            text={t('explore.costKindChip', { kinds: query.costKinds.map((kind) => t(COST_KIND_WORDS[kind])).join(t('explore.or')) })}
            onRemove={(button) => {
              removeChip(button, { costKinds: [] });
            }}
          />
        )}
        {query.tagValues === 'latest' ? (
          <Chip
            text={t('explore.tagValuesChip')}
            onRemove={(button) => {
              removeChip(button, { tagValues: 'as_charged' });
            }}
          />
        ) : null}
        <AddFilter query={query} coverage={coverage} period={period} onChange={onChange} />
      </div>
      {customFor === null ? null : (
        <CustomRange
          label={customFor === 'period' ? t('explore.customPeriod') : t('explore.customCompare')}
          // The fields open with the dates on screen, so a small change needs no typing of the whole range.
          initial={customFor === 'period' ? period : period === undefined ? undefined : (resolveComparison(query.compare, period) ?? undefined)}
          onCancel={() => {
            setCustomFor(null);
          }}
          onApply={(token) => {
            setCustomFor(null);
            set(customFor === 'period' ? { period: token } : { compare: token });
          }}
        />
      )}
    </div>
  );
}

// An invisible custom range label that sets the width of its select, so a custom range never moves the sentence.
function RangeSizer() {
  const format = useFormat();
  return (
    <span className={styles.wordSizer} aria-hidden="true">
      {format.period(WIDE_RANGE)}
    </span>
  );
}

function FilterChip({ filter, onRemove }: { filter: QueryFilter; onRemove: (button: HTMLElement) => void }) {
  const t = useT();
  return <Chip text={filterText(filter, t)} onRemove={onRemove} />;
}

function Chip({ text, onRemove }: { text: string; onRemove: (button: HTMLElement) => void }) {
  const t = useT();
  return (
    <span className={styles.chip}>
      <span className={styles.chipText} title={text}>
        {text}
      </span>
      <button
        type="button"
        className={styles.chipRemove}
        data-chip-remove=""
        onClick={(event) => {
          onRemove(event.currentTarget);
        }}
      >
        <span aria-hidden="true">×</span>
        <span className="sr-only">{t('explore.removeFilter', { filter: text })}</span>
      </button>
    </span>
  );
}

interface CustomRangeProps {
  label: string;
  initial: Period | undefined;
  onApply: (token: string) => void;
  onCancel: () => void;
}

function CustomRange({ label, initial, onApply, onCancel }: CustomRangeProps) {
  const t = useT();
  const fromId = useId();
  const toId = useId();
  const [from, setFrom] = useState(initial?.from ?? '');
  const [to, setTo] = useState(initial?.to ?? '');
  const valid = from !== '' && to !== '' && from <= to;
  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    if (valid) onApply(rangeToken({ from, to }));
  };
  return (
    <form className={styles.custom} onSubmit={submit} aria-label={label}>
      <label htmlFor={fromId}>{t('explore.from')}</label>
      <input
        id={fromId}
        className="input"
        type="date"
        value={from}
        onChange={(event) => {
          setFrom(event.target.value);
        }}
      />
      <label htmlFor={toId}>{t('explore.to')}</label>
      <input
        id={toId}
        className="input"
        type="date"
        value={to}
        onChange={(event) => {
          setTo(event.target.value);
        }}
      />
      <button type="submit" className="button" disabled={!valid}>
        {t('explore.apply')}
      </button>
      <button type="button" className="link-button" onClick={onCancel}>
        {t('common.cancel')}
      </button>
      {from !== '' && to !== '' && from > to ? <p className="field-error">{t('explore.rangeError')}</p> : null}
    </form>
  );
}

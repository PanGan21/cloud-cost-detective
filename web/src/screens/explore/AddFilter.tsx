import { useId, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { BreakdownRequest, Coverage, DimensionKey, Period, TagValues } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { COST_KIND_LABELS, dimensionHeading, keyLabel } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { FIXED_DIMENSIONS, sameKey, tagDimension } from '../../state/dimensions.ts';
import { COST_KINDS, filterForKey, toScope, withFilter, type ExploreQuery } from '../../state/exploreQuery.ts';
import { Menu } from './Menu.tsx';
import { useMenu } from './menuContext.ts';
import styles from './Explore.module.css';

const VALUE_LIMIT = 100;

interface AddFilterProps {
  query: ExploreQuery;
  coverage: Coverage;
  period: Period | undefined;
  onChange: (query: ExploreQuery) => void;
}

// The filter menu: a filter on any dimension, the cost kinds, and which tag values to use.
export function AddFilter({ query, coverage, period, onChange }: AddFilterProps) {
  const t = useT();
  const tagValuesName = useId();
  return (
    <Menu label={t('explore.addFilter')}>
      <FilterForm query={query} coverage={coverage} period={period} onChange={onChange} />
      <fieldset className={styles.fieldset}>
        <legend>{t('explore.costKinds')}</legend>
        {COST_KINDS.map((kind) => (
          <label key={kind} className={styles.check}>
            <input
              type="checkbox"
              checked={query.costKinds.includes(kind)}
              onChange={(event) => {
                const costKinds = event.target.checked
                  ? COST_KINDS.filter((item) => item === kind || query.costKinds.includes(item))
                  : query.costKinds.filter((item) => item !== kind);
                onChange({ ...query, costKinds });
              }}
            />
            {t(COST_KIND_LABELS[kind])}
          </label>
        ))}
        <p className="small-note">{t('explore.costKindsHelp')}</p>
      </fieldset>
      <fieldset className={styles.fieldset}>
        <legend>{t('explore.tagValues')}</legend>
        {(['as_charged', 'latest'] as const satisfies readonly TagValues[]).map((value) => (
          <label key={value} className={styles.check}>
            <input
              type="radio"
              name={tagValuesName}
              checked={query.tagValues === value}
              onChange={() => {
                onChange({ ...query, tagValues: value });
              }}
            />
            {value === 'as_charged' ? t('explore.tagValues.asCharged') : t('explore.tagValues.latest')}
          </label>
        ))}
      </fieldset>
    </Menu>
  );
}

function FilterForm({ query, coverage, period, onChange }: AddFilterProps) {
  const t = useT();
  const dimensionId = useId();
  const valueId = useId();
  const [dimension, setDimension] = useState<string>('service');
  const [choice, setChoice] = useState('');
  const menu = useMenu();
  const request: BreakdownRequest | undefined =
    period === undefined
      ? undefined
      : {
          period,
          dimension,
          top_n: VALUE_LIMIT,
          measure: query.measure,
          tag_values: query.tagValues,
          scope: toScope(query.filters.filter((filter) => filter.dimension !== dimension), query.costKinds),
        };
  const values = useAnalytics('breakdown', api.breakdown, request);
  const keys: DimensionKey[] = [];
  for (const group of values.data?.groups ?? []) {
    for (const row of group.rows) {
      if (row.key.kind !== 'other' && !keys.some((key) => sameKey(key, row.key))) keys.push(row.key);
    }
  }
  const selected = keys[Number.parseInt(choice, 10)];

  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    const filter = selected === undefined ? undefined : filterForKey(dimension, selected);
    if (filter === undefined) return;
    onChange({ ...query, filters: withFilter(query.filters, filter) });
    setChoice('');
    menu.close();
  };

  return (
    <form className={styles.filterForm} onSubmit={submit}>
      <label htmlFor={dimensionId}>{t('explore.filterDimension')}</label>
      <select
        id={dimensionId}
        className="select"
        value={dimension}
        onChange={(event) => {
          setDimension(event.target.value);
          setChoice('');
        }}
      >
        {FIXED_DIMENSIONS.map((item) => (
          <option key={item} value={item}>
            {dimensionHeading(item, t)}
          </option>
        ))}
        {coverage.tag_keys.map((key) => (
          <option key={key} value={tagDimension(key)}>
            {dimensionHeading(tagDimension(key), t)}
          </option>
        ))}
      </select>
      <label htmlFor={valueId}>{t('explore.filterValue')}</label>
      <select
        id={valueId}
        className="select"
        value={choice}
        disabled={keys.length === 0}
        onChange={(event) => {
          setChoice(event.target.value);
        }}
      >
        <option value="">{values.isPending ? t('common.loading') : t('explore.chooseValue')}</option>
        {keys.map((key, index) => (
          <option key={`${key.kind}:${key.value ?? ''}`} value={String(index)}>
            {keyLabel(dimension, key, t)}
          </option>
        ))}
      </select>
      {/* aria-disabled keeps focus on the button after it adds a filter, where disabled would drop focus to the body. */}
      <button type="submit" className="button" aria-disabled={selected === undefined}>
        {t('explore.addFilterSubmit')}
      </button>
      {values.isError ? <ProblemNote error={values.error} /> : null}
    </form>
  );
}

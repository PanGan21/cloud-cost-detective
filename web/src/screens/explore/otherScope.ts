import type { CostKind, DimensionKey, Filter, Money, Scope } from '../../api/types.ts';
import type { QueryFilter } from '../../state/exploreQuery.ts';
import { recordsScope } from '../../state/records.ts';

// The "other" row holds every value that has no row of its own, inside the filters of the question.
// With a filter on the grouped dimension, those are its values minus the shown ones. A filter that leaves
// values out leaves them out of "other" too. Without one,
// they are all values except the shown ones and except the records with no value.
export function otherScope(filters: readonly QueryFilter[], dimension: string, shown: readonly DimensionKey[], costKind: CostKind, amount: Money): Scope | undefined {
  const scope = recordsScope(
    filters.filter((filter) => filter.dimension !== dimension),
    costKind,
    amount,
  );
  const values = shown.flatMap((key) => (key.kind === 'value' && key.value !== undefined ? [key.value] : []));
  const own = filters.find((filter) => filter.dimension === dimension);
  let filter: Filter = { dimension, values, missing: true, exclude: true };
  if (own?.exclude === true) {
    filter = {
      dimension,
      values: [...new Set([...own.values, ...values])],
      missing: true,
      exclude: true,
    };
  } else if (own !== undefined) {
    // The missing row has a row of its own, so "other" never holds the records with no value.
    const rest = own.values.filter((value) => !values.includes(value));
    if (rest.length === 0) return undefined;
    filter = { dimension, values: rest };
  }
  return { ...scope, filters: [...(scope.filters ?? []), filter] };
}

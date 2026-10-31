import { api } from '../api/endpoints.ts';
import { useAnalytics, useCoverage, usePrices } from '../api/queries.ts';
import type { BreakdownRequest } from '../api/types.ts';
import { addDays } from '../format/dates.ts';

const SKU_DAYS = 90;
const SKU_LIMIT = 100;

// The SKUs of the bill in the last 90 days with data, and the SKUs and types of the user prices. The price form
// suggests them (section 13.5.10).
export function useSkuSuggestions(): string[] {
  const end = useCoverage().data?.data_end_date;
  const request: BreakdownRequest | undefined =
    end === undefined
      ? undefined
      : { dimension: 'sku', measure: 'effective', tag_values: 'as_charged', period: { from: addDays(end, 1 - SKU_DAYS), to: end }, top_n: SKU_LIMIT };
  const skus = useAnalytics('breakdown', api.breakdown, request).data;
  const prices = usePrices();
  const names = [
    ...(skus?.groups ?? []).flatMap((group) => group.rows.flatMap((row) => (row.key.kind === 'value' && row.key.value !== undefined ? [row.key.value] : []))),
    ...(prices.data?.prices ?? []).map((price) => price.sku_or_type),
  ];
  return [...new Set(names)].sort();
}

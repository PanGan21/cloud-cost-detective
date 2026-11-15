import type { PriceVolumeSplit } from '../api/types.ts';
import type { MessageId } from '../i18n/messages.ts';
import type { Translate } from '../i18n/t.ts';

const REASONS: Record<NonNullable<PriceVolumeSplit['reason']>, MessageId> = {
  no_quantity: 'bridge.split.noQuantity',
  unit_mismatch: 'bridge.split.unitMismatch',
  credits: 'bridge.split.credits',
  totals: 'bridge.split.totals',
};

// Why a split, or a part of it, has no usage and price, in the words of the bridge and the Explore table.
export function splitReasonText(reason: PriceVolumeSplit['reason'], t: Translate): string {
  return t(REASONS[reason ?? 'no_quantity']);
}

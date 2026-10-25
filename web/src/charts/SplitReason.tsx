import type { CostKind, PriceVolumeSplit } from '../api/types.ts';
import { Amount } from '../components/Amount.tsx';
import { useT } from '../i18n/t.ts';
import { splitReasonText } from './splitReasonText.ts';
import styles from './SplitReason.module.css';

// The table cell of the part without usage quantity: the amount, with its reason under it.
export function WithoutQuantityCell({ split, kind }: { split: PriceVolumeSplit; kind: CostKind }) {
  const t = useT();
  if (!split.available || split.without_quantity === undefined) return '–';
  return (
    <span className={styles.cell}>
      <Amount money={split.without_quantity} kind={kind} signed mono />
      <span className="small-note">{splitReasonText(split.without_quantity_reason, t)}</span>
    </span>
  );
}

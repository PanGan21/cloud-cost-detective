import type { ImportState, SourcePartition } from '../../api/types.ts';
import type { Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';

export const IMPORT_STATE_LABELS: Record<ImportState, MessageId> = {
  received: 'import.state.received',
  mapped: 'import.state.mapped',
  validated: 'import.state.validated',
  committing: 'import.state.committing',
  committed: 'import.state.committed',
  failed: 'import.state.failed',
  cancelled: 'import.state.cancelled',
  deleted: 'import.state.deleted',
};

// "September 2026 for account prod-main". Replacement questions and notes name each source partition.
export function partitionName(partition: SourcePartition, format: Formatters, t: Translate): string {
  return t('import.partition', { month: format.monthYear(partition.billing_period_start), account: partition.billing_account_id });
}

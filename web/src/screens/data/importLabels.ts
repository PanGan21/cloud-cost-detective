import type { ImportState, SourcePartition } from '../../api/types.ts';
import type { Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';

// An unfinished import shows one plain note in all three states. The flow shows the step itself.
export const IMPORT_STATE_LABELS: Record<ImportState, MessageId> = {
  received: 'import.state.pending',
  mapped: 'import.state.pending',
  validated: 'import.state.pending',
  committing: 'import.state.committing',
  committed: 'import.state.committed',
  failed: 'import.state.failed',
  cancelled: 'import.state.cancelled',
  deleted: 'import.state.deleted',
};

// These imports wait in the import flow. The user can continue or delete them.
export const UNFINISHED: readonly ImportState[] = ['received', 'mapped', 'validated'];

// These imports have no records in the workspace, so their counts show a dash.
export const WITHOUT_RECORDS: readonly ImportState[] = ['failed', 'cancelled', 'deleted'];

// Each line of the import history names what happened at that state change.
export const IMPORT_EVENT_LABELS: Record<ImportState, MessageId> = {
  received: 'import.event.received',
  mapped: 'import.event.mapped',
  validated: 'import.event.validated',
  committing: 'import.event.committing',
  committed: 'import.event.committed',
  failed: 'import.event.failed',
  cancelled: 'import.event.cancelled',
  deleted: 'import.event.deleted',
};

// "September 2026 for account prod-main". Replacement questions and notes name each source partition.
export function partitionName(partition: SourcePartition, format: Formatters, t: Translate): string {
  return t('import.partition', { month: format.monthYear(partition.billing_period_start), account: partition.billing_account_id });
}

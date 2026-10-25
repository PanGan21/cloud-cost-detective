import { useCoverage } from '../../api/queries.ts';
import type { FindingSummary, Suppression } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import type { SuppressionDeletion } from '../../state/useDeleteSuppression.ts';
import { impactLabel, ruleSettingsHref, type ImpactFinding } from './findingText.ts';
import styles from './Findings.module.css';

// The impact with its label. Anomaly impacts are cost increases, so they carry a "+".
// A table shows the amount in Mono, so the digits of the rows align (section 13.3.4).
export function ImpactText({ finding, stacked = false, mono = false }: { finding: ImpactFinding; stacked?: boolean; mono?: boolean }) {
  const t = useT();
  const format = useFormat();
  const amount = <Amount money={finding.impact} signed tone mono={mono} />;
  const dataEnd = useCoverage().data?.data_end_date;
  const label = impactLabel(finding, t, format.date, dataEnd);
  if (!stacked) return <Msg id="impact.value" values={{ amount, label }} />;
  return (
    <>
      {amount}
      <span className={styles.impactLabel}>{label}</span>
    </>
  );
}

// The suppression that hides a finding: the finding whose dismissal made it, its expiry, and "Delete suppression".
// The line names the finding in text, with no link, so the line has one action.
export function SuppressionNote({ suppression, deletion }: { suppression: Suppression; deletion: SuppressionDeletion }) {
  const t = useT();
  const format = useFormat();
  const source = suppression.source_finding_title;
  return (
    <span className={styles.secondary}>
      {suppression.expires_at === undefined
        ? t('findings.hiddenNoExpiry', { source })
        : t('findings.hiddenUntil', { source, date: format.instantDate(suppression.expires_at) })}{' '}
      {/* An action, not a note: it shows in the link color, so it does not read as muted text. */}
      <button
        type="button"
        className={cx('link-button', styles.action)}
        onClick={() => void deletion.remove(suppression)}
        aria-disabled={deletion.deleting !== undefined}
      >
        {t('findings.deleteSuppression')}
      </button>
    </span>
  );
}

// "Deleted the suppression. 5 findings are open again. Undo", like the message of a review action.
export function SuppressionUndo({ deletion }: { deletion: SuppressionDeletion }) {
  const t = useT();
  const deleted = deletion.deleted;
  if (deleted === null) return null;
  return (
    <UndoMessage
      key={deleted.id}
      attempt={deletion.failedRestores}
      message={t('suppression.deleted', { count: deleted.count })}
      onUndo={() => void deletion.restore()}
      onTimeout={deletion.end}
    />
  );
}

// Why a finding ended: the tool no longer detects it, or it no longer passes the limits that the user set.
export function EndedNote({ finding }: { finding: Pick<FindingSummary, 'detection_state' | 'no_longer_detected_at' | 'ended_by_limits'> }) {
  const t = useT();
  const format = useFormat();
  if (finding.detection_state !== 'no_longer_detected' || finding.no_longer_detected_at === undefined) return null;
  return (
    <span className={styles.secondary}>
      {finding.ended_by_limits === true ? t('findings.endedByLimits') : t('findings.endedSince', { date: format.instantDate(finding.no_longer_detected_at) })}
    </span>
  );
}

// A disabled rule does not check its findings again, so they keep their state (section 5.6).
export function RuleOffNote({ ruleId, name }: { ruleId: string; name: string }) {
  const t = useT();
  return (
    <span className={styles.secondary}>
      {t('findings.ruleOff', { name })} <AppLink href={ruleSettingsHref(ruleId)}>{t('findings.ruleOffLink', { name })}</AppLink>
    </span>
  );
}

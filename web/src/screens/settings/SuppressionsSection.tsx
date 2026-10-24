import { useRef } from 'react';
import { useSuppressions } from '../../api/queries.ts';
import type { Suppression } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useDeleteSuppression, type SuppressionDeletion } from '../../state/useDeleteSuppression.ts';
import { SuppressionUndo } from '../findings/FindingParts.tsx';
import { findingHref, scopeText } from '../findings/findingText.ts';
import { TableFrame } from '../../components/TableFrame.tsx';

// Active suppressions with their rule, scope, and expiry date, and "Delete" for each one (section 13.5.10).
export function SuppressionsSection() {
  const t = useT();
  const suppressions = useSuppressions();
  const heading = useRef<HTMLHeadingElement>(null);
  const deletion = useDeleteSuppression(() => heading.current);
  return (
    <section id="suppressions" className="section" aria-labelledby="settings-suppressions">
      <h2 ref={heading} id="settings-suppressions" className="section-heading" tabIndex={-1}>
        {t('settings.suppressions')}
      </h2>
      <p className="small-note">{t('settings.suppressionsHelp')}</p>
      <QueryStatus query={suppressions} />
      {suppressions.data === undefined ? null : (
        <SuppressionTable suppressions={suppressions.data.suppressions} deletion={deletion} />
      )}
      {deletion.error === null ? null : <ProblemNote error={deletion.error} />}
      <SuppressionUndo deletion={deletion} />
    </section>
  );
}

function SuppressionTable({ suppressions, deletion }: { suppressions: readonly Suppression[]; deletion: SuppressionDeletion }) {
  const t = useT();
  if (suppressions.length === 0) return <p>{t('settings.noSuppressions')}</p>;

  return (
    <>
      <TableFrame label={t('table.suppressions')}>
        <table className="ledger stack-table">
          <thead>
            <tr>
              <th scope="col">{t('settings.suppression.rule')}</th>
              <th scope="col">{t('settings.suppression.scope')}</th>
              <th scope="col">{t('settings.suppression.expires')}</th>
              <th scope="col" className="number">
                {t('settings.suppression.hidden')}
              </th>
              <th scope="col">{t('settings.suppression.source')}</th>
              <th scope="col">
                <span className="sr-only">{t('settings.suppression.delete')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {suppressions.map((suppression) => (
              <SuppressionRow
                key={suppression.id}
                suppression={suppression}
                deleting={deletion.deleting === suppression.id}
                onDelete={() => void deletion.remove(suppression)}
              />
            ))}
          </tbody>
        </table>
      </TableFrame>
    </>
  );
}

function SuppressionRow({ suppression, deleting, onDelete }: { suppression: Suppression; deleting: boolean; onDelete: () => void }) {
  const t = useT();
  const format = useFormat();
  const scope = scopeText(suppression.scope, t, format);
  return (
    <tr>
      <th scope="row">{suppression.rule_name}</th>
      <td data-label={t('settings.suppression.scope')}>{scope}</td>
      <td data-label={t('settings.suppression.expires')}>
        {suppression.expires_at === undefined ? t('settings.suppression.noExpiry') : format.instantDate(suppression.expires_at)}
      </td>
      <td data-label={t('settings.suppression.hidden')} className="number">
        {format.count(suppression.hidden_count)}
      </td>
      <td data-label={t('settings.suppression.source')}>
        <AppLink href={findingHref(suppression.source_finding_key)}>{suppression.source_finding_title}</AppLink>
      </td>
      <td>
        <button
          type="button"
          className="button"
          aria-disabled={deleting}
          aria-label={t('settings.suppression.deleteLabel', { rule: suppression.rule_name, scope })}
          onClick={onDelete}
        >
          {t('settings.suppression.delete')}
        </button>
      </td>
    </tr>
  );
}

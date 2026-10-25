import { useState } from 'react';
import { api } from '../../api/endpoints.ts';
import type { Period } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { toScope, type ExploreQuery } from '../../state/exploreQuery.ts';
import styles from './Explore.module.css';

interface ExploreActionsProps {
  query: ExploreQuery;
  period: Period;
  hasRecords: boolean;
  // The currencies of the table. The file has a currency column, and the button says when it mixes them.
  currencies: string[];
}

// "Download records" under the table. The download holds the cost records behind the table, of the current period.
// The row always shows, so the page does not move. With no records, the download is off.
export function ExploreActions({ query, period, hasRecords, currencies }: ExploreActionsProps) {
  const t = useT();
  const format = useFormat();
  const announce = useAnnounce();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const downloadRecords = async () => {
    if (busy || !hasRecords) return;
    setBusy(true);
    setError(null);
    try {
      const file = await api.downloadRecords({ scope: toScope(query.filters, query.costKinds), tag_values: query.tagValues, period });
      announce(t('explore.downloaded', { name: file }));
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className={styles.actions}>
      <button type="button" className="button" aria-disabled={busy || !hasRecords} onClick={() => void downloadRecords()}>
        {t('explore.downloadRecordsFor', { period: format.period(period) })}
      </button>
      {currencies.length > 1 ? <p className="small-note">{t('explore.downloadCurrencies', { currencies: format.list(currencies) })}</p> : null}
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}

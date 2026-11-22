import type { UseQueryResult } from '@tanstack/react-query';
import type { FindingList } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { QueryStatus } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { findingHref, findingsHref } from '../findings/findingText.ts';
import { ImpactText } from '../findings/FindingParts.tsx';
import styles from './Overview.module.css';

const NEXT_LIMIT = 3;

// The top open findings of the currency by priority. Each row opens the finding (section 13.5.3).
export function WhatNext({ currency, query }: { currency: string; query: UseQueryResult<FindingList> }) {
  const t = useT();
  const format = useFormat();
  const list = query.data;
  return (
    <section className="section" aria-labelledby="overview-next">
      <div className="section-header">
        <h2 id="overview-next" className="section-heading">
          {t('overview.next')}
        </h2>
        {list === undefined || list.total === 0 ? null : (
          <AppLink href={findingsHref(currency)}>{t('overview.seeAll', { count: list.total, currency })}</AppLink>
        )}
      </div>
      {list === undefined ? <QueryStatus query={query} /> : null}
      {list?.findings.length === 0 ? <p>{t('overview.noFindings', { currency })}</p> : null}
      {list === undefined || list.findings.length === 0 ? null : (
        <ol className={styles.next}>
          {list.findings.slice(0, NEXT_LIMIT).map((finding) => (
            <li key={finding.key} className={styles.nextRow}>
              <AppLink href={findingHref(finding.key)} className={styles.nextTitle} data-nav-row>
                <bdi className={styles.clamp}>{format.serverText(finding.title)}</bdi>
              </AppLink>
              <span className={styles.nextImpact}>
                <ImpactText finding={finding} />
              </span>
              <span className={styles.nextConfidence}>{t('overview.confidence', { value: finding.confidence })}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

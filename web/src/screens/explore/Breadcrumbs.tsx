import { AppLink } from '../../components/AppLink.tsx';
import { dimensionName, filterText } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { breadcrumbs, exploreSearch, type ExploreQuery } from '../../state/exploreQuery.ts';
import { href } from '../../state/url.ts';
import styles from './Explore.module.css';
import { cx } from '../../components/cx.ts';

// "All costs › Object Storage › by resource". A click on a step returns to it.
export function Breadcrumbs({ query }: { query: ExploreQuery }) {
  const t = useT();
  const steps = breadcrumbs(query);
  return (
    <nav aria-label={t('explore.breadcrumbs')} className={styles.crumbsNav}>
      <ol className={styles.crumbs}>
        {steps.map((step, index) => {
          const label = step.filter === undefined ? t('explore.allCosts') : filterText(step.filter, t, true);
          const current = index === steps.length - 1;
          return (
            <li key={step.filter?.dimension ?? 'all'}>
              {current ? (
                <span className={styles.crumb} title={label}>
                  {label}
                </span>
              ) : (
                <AppLink href={href('/explore', exploreSearch(step.query))} className={cx('quiet-link', styles.crumb)} title={label}>
                  {label}
                </AppLink>
              )}
            </li>
          );
        })}
        <li aria-current="page">{t('explore.byDimension', { dimension: dimensionName(query.by, t) })}</li>
      </ol>
    </nav>
  );
}

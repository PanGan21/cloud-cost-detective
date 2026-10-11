import { useIntl } from 'react-intl';
import type { QueryRef, SummaryGroup } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import { href, usePathname, withParam, type RawSearch } from '../../state/url.ts';
import { pickGroup, recordsTarget, type OverviewState } from './model.ts';
import styles from './Overview.module.css';
import { cx } from '../../components/cx.ts';

// The Overview shows one currency. This line links to the overview of each other currency (section 13.3.3).
export function OtherCurrencies({
  state,
  groups,
  queryRef,
  search,
}: {
  state: OverviewState;
  groups: SummaryGroup[];
  queryRef: QueryRef | null;
  search: RawSearch;
}) {
  const t = useT();
  const format = useFormat();
  const intl = useIntl();
  const pathname = usePathname();
  const others = state.coverage.currencies.map((item) => item.currency).filter((currency) => currency !== state.currency);
  if (others.length === 0) return null;
  return (
    <section className={cx('section', styles.otherCurrencies)}>
      {others.map((currency) => {
        const group = pickGroup(groups, currency);
        const accounts = state.coverage.accounts
          .filter((account) => account.currencies.includes(currency))
          .map((account) => account.billing_account_id);
        return (
          <div key={currency}>
            <p>
              {group === undefined ? (
                t('overview.otherCurrencyNoCost', { currency })
              ) : (
                <Msg
                  id="overview.otherCurrency"
                  values={{
                    amount: (
                      <Amount
                        money={group.net}
                        kind={group.cost_kind}
                        records={recordsTarget(state, group.net, group.cost_kind, [t('records.context.net'), format.period(state.period)], [state.period], [], queryRef)}
                      />
                    ),
                    accounts: intl.formatList(accounts, { type: 'conjunction' }),
                    count: accounts.length,
                  }}
                />
              )}
            </p>
            <AppLink href={href(pathname, withParam(search, 'currency', currency))}>{t('overview.openCurrency', { currency })}</AppLink>
          </div>
        );
      })}
      <p className="small-note">{t('overview.currencyNote', { currencies: intl.formatList(others, { type: 'conjunction' }) })}</p>
    </section>
  );
}

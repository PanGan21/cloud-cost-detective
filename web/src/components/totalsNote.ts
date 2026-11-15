import type { Coverage, Period, TotalsAccount } from '../api/types.ts';
import { monthsBetween } from '../format/dates.ts';
import type { Translate } from '../i18n/t.ts';

// The cost APIs of a quick start give other service names than the line items of a bill (section 5.12.11). Thus a
// period with both kinds gets a note.
export function totalsNote(coverage: Coverage, periods: readonly Period[], t: Translate): string | undefined {
  let totals = false;
  let lineItems = false;
  for (const period of periods) {
    for (const month of monthsBetween(period.from, period.to)) {
      const from = month.from > period.from ? month.from : period.from;
      const to = month.to < period.to ? month.to : period.to;
      for (const account of coverage.accounts) {
        if (account.first_date > to || account.last_date < from) continue;
        if (account.totals_months.includes(month.from.slice(0, 7))) totals = true;
        else lineItems = true;
      }
    }
  }
  return totals && lineItems ? t('coverage.totalsServices') : undefined;
}

// An account with the totals of a quick start in one period only shows one change: its account total (section 5.3.3,
// rule 8). The note names the period of the totals, for example "September has totals only, from AWS cost totals."
export function accountTotalsNote(accounts: readonly TotalsAccount[] | undefined, names: { earlier: string; later: string }, t: Translate): string | undefined {
  const sentences = (accounts ?? []).map((account) =>
    t(account.connection === undefined || account.connection === '' ? 'coverage.accountTotalsNoName' : 'coverage.accountTotals', {
      period: account.totals_b ? names.later : names.earlier,
      connection: account.connection ?? '',
      account: account.billing_account_id,
    }),
  );
  return sentences.length === 0 ? undefined : sentences.join(' ');
}

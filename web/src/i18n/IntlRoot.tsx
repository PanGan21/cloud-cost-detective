import { useEffect, type ReactNode } from 'react';
import { IntlProvider } from 'react-intl';
import { useSettings } from '../api/queries.ts';
import { supportedLocale } from '../format/number.ts';
import { isTimeZone } from '../format/timeZones.ts';
import { messages } from './messages.ts';

const SOURCE_LOCALE = 'en';

// English is the only language of this release. The number format setting picks the locale for numbers only.
// Dates use the UI language, the default locale (see useFormat).
export function IntlRoot({ children }: { children: ReactNode }) {
  const settings = useSettings();
  const numberFormat = settings.data?.number_format ?? 'system';
  const browserLocale = supportedLocale(navigator.language, 'en-US');
  const locale = numberFormat === 'system' ? browserLocale : supportedLocale(numberFormat, browserLocale);
  const reportingTimeZone = settings.data?.reporting_time_zone;
  const timeZone = reportingTimeZone !== undefined && isTimeZone(reportingTimeZone) ? reportingTimeZone : undefined;
  const theme = settings.data?.theme ?? 'system';

  useEffect(() => {
    if (theme === 'system') {
      delete document.documentElement.dataset.theme;
    } else {
      document.documentElement.dataset.theme = theme;
    }
  }, [theme]);

  return (
    <IntlProvider
      locale={locale}
      defaultLocale={SOURCE_LOCALE}
      messages={messages}
      {...(timeZone === undefined ? {} : { timeZone })}
    >
      {children}
    </IntlProvider>
  );
}

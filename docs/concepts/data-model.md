# Data model

This page explains the words and rules behind the numbers. You do not need it to use the tool. It helps when a number looks different from your bill.

## Measures

A measure is the cost column that a result sums.

| Measure | Meaning | Use |
|---|---|---|
| Effective cost | The billed cost with commitment purchases spread over the period that they cover. | The default for the UI, the reports, and the rules. |
| Billed cost | The amount on the invoice. | Compare totals with an invoice. |
| List cost | The cost at public prices with no discount. | See the effect of discounts. Records with no list cost are not in its sums. |

Explore also shows net cost and credits. The CLI selects the measure with `--measure effective`, `billed`, or `list`.

If a file has no effective cost, the effective cost equals the billed cost. A commitment purchase then stays on its charge date. FOCUS exports have effective cost. CUR files do not.

## Cost kinds

The cost kind is the origin of an amount:

| Cost kind | Meaning | Example |
|---|---|---|
| Actual | From a bill. | `4,812.40 USD` |
| Estimated | Calculated by a tool. Charts show it with a hatch. | `≈ 310.00 USD est.` |
| Allocated | A share of a shared cost, for example the cost of a Kubernetes workload from OpenCost. Charts show it with a dotted outline. | `1,200.00 USD alloc.` |

Totals never add allocated amounts to actual amounts, because allocated amounts are shares of actual amounts. Each result keeps the cost kinds apart.

## Credits and charge categories

Each record has a charge category: `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. Results show gross cost, credits and refunds, and net cost as separate values. Anomaly rules use only `usage` rows, because a credit on one day can make a flat cost look like a change.

## Currencies

The tool has no exchange rates. Each result groups by currency. No total adds amounts in different currencies. The Overview shows the main currency, which has the most cost, and links to each other currency. The Findings screen has one table for each currency.

Amounts use the minor units of each currency, for example 2 decimals for USD and 0 for JPY. The tool calculates with exact decimals and rounds only to show a value. Thus a shown total can differ from the sum of its shown parts by one minor unit.

## Dates and time zones

- The **charge date** is the date of a charge in the time zone of its source. Daily totals use the charge date.
- Each import has a source time zone. AWS, Azure, and FOCUS files use UTC. Google Cloud uses `America/Los_Angeles`, because Google Cloud bills its days in Pacific time.
- A charge that is longer than one day spreads over its days. For example, a monthly charge of October counts one part on each day of October.
- The UI and the CLI show times in the reporting time zone of the workspace. The default is the time zone of the computer.

If two sources use different time zones, the Data screen says so, for example "Daily totals use dates in 2 time zones: UTC and America/Los_Angeles."

## Provisional days and the reference date

Cloud providers often add charges to the newest days later. Thus the tool treats the newest days as provisional:

- The **data end date** is the newest charge date of your data.
- The **settle window** is the last days up to the data end date. The default is 2 days.
- The **reference date** is the data end date minus the settle window. Data that ends on the last day of a month is a closed month. Then the reference date is the data end date.

Rules do not use provisional days. Charts show them with a provisional mark. Relative periods, such as "last 30 days", end at the reference date, not today. Thus the same data gives the same results on any day.

Change the settle window in **Settings**, **Data**, or with `ccd settings set settle_window_days N`.

## Duplicates and restated months

A second import of the same data never counts a cost two times. The tool uses three levels of protection:

1. **The same file.** The tool finds an exact re-import from the hash of the file and stops.
2. **The same line.** A row that is equal to a record in the workspace is a duplicate. The tool skips it.
3. **A changed line.** A row with the same key and another amount is a conflict. Cloud providers sometimes restate past charges, so this is normal.

For a conflict, you select **Replace**, **Skip**, or **Cancel**. Replace works on a full month of one account of one provider. The tool calls this a source partition. The replaced records stay in the workspace. A deletion of the import restores them.

A billing connection always replaces the full month with the newest export. A file that you import for a month of a billing connection asks first. Its default is to keep the data of the connection.

## Months of a quick start

A quick start gives daily totals with no resource IDs. An export or a file of the same account replaces the totals month by month. Thus a month has the totals or the line items, never both. The service names of the totals can differ from the names in the bill. The rules do not compare the two, so the change gives no false finding.

## A month in figures

All impact and savings figures use a month of 30.44 days (365.25 ÷ 12). Period selectors use calendar months.

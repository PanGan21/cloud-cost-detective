# FOCUS files

The [FinOps Open Cost and Usage Specification](https://focus.finops.org/) (FOCUS) is an open format for billing data. Many providers can export FOCUS files. The tool reads them with the built-in profile **Generic FOCUS**. It reads FOCUS 1.0-preview, 1.0, and 1.2 files.

You can also make a file in this format yourself, for example from another billing system. The tool calls this format the generic billing format.

## Import a FOCUS file

```bash
ccd import focus-2026-09.parquet
```

Or drop the file on the first screen or on the Data screen. The tool selects **Generic FOCUS** when the column names match. The profile uses UTC.

If the file has no `ProviderName` or `BillingAccountId` column, give the values for the whole file:

```bash
ccd import costs.csv --provider "Acme Cloud" --account acme-main
```

## Columns

The tool needs four columns. The other columns add detail.

| Column | Required | Notes |
|---|---|---|
| `ChargePeriodStart` | Yes | An ISO 8601 date or date-time. |
| `BilledCost` | Yes | A decimal number. Credits and refunds can be negative. |
| `BillingCurrency` | Yes | An ISO 4217 code, for example `USD`. If the file has no currency column, select one currency for the import. |
| `ServiceName` | Yes | Free text. |
| `ChargePeriodEnd` | No | Empty means the start plus one day. |
| `EffectiveCost` | No | Empty means the billed cost. Then commitment purchases are not spread. |
| `ListCost` | No | The cost at public prices. Savings estimates can use it. |
| `ServiceCategory` | No | Empty means a value from the service name. |
| `ProviderName` | No | Use `--provider` when the file has no such column. |
| `BillingAccountId` | No | Use `--account` when the file has no such column. |
| `SubAccountId` | No | A project, a subscription, or a linked account. |
| `ResourceId`, `ResourceName` | No | Findings about single resources need `ResourceId`. |
| `RegionId`, `SkuId`, `SkuPriceId` | No | |
| `PricingCategory` | No | `standard`, `committed`, `dynamic`, or `other`. |
| `ConsumedQuantity`, `ConsumedUnit` | No | The usage and price split and the unit price rules need them. |
| `ChargeCategory` | No | `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. Empty means `usage` for positive amounts and `adjustment` for negative amounts. |
| `ChargeFrequency` | No | `usage_based`, `recurring`, or `one_time`. |
| `BillingPeriodStart` | No | The invoice month. Empty means the month of the charge date. |
| `Tags` | No | A JSON object, or `key=value;key=value` text. Columns with the prefix `tag:` are also tags. |
| `x_LineItemId` | No | A unique line ID. Duplicate detection uses it. |
| `x_CostKind` | No | `actual` (default), `estimated`, or `allocated`. |
| `x_SourceTimeZone` | No | An IANA time zone for the row. |

The tool reads the FOCUS values with capitals, for example `Usage-Based`. Column names of the files of one folder that differ only in letter case are one column.

For FOCUS 1.0-preview files, the tool reads the `PricingCategory` value `On-Demand` as `standard` and `Commitment-Based` as `committed`.

An unknown value in `ChargeFrequency` or `PricingCategory` gives a warning. The row keeps its cost, and the field stays empty. An unknown value in `ChargeCategory` also gives a warning. The tool then uses `usage` for positive amounts and `adjustment` for negative amounts. A `Tags` value that the tool cannot read also gives a warning. The row then has no tags from that value. A value `NULL`, in any letter case, is an empty value.

## A minimal file

```text
ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId
2026-09-01,12.40,USD,Object Storage,Acme Cloud,acme-main
2026-09-01,30.00,USD,Compute,Acme Cloud,acme-main
```

## Other column names

A file with other column names gets a proposed mapping from the header names. Fix the mapping in the step **Match columns**, and save it as a profile. A mapping can also set a constant value, join two columns, set a date format, or use a comma as the decimal separator. Export a profile with `ccd mappings export ID FILE` and share it as a YAML file. A mapping profile can also be a plugin.

## Decimal comma

A CSV file with the delimiter `;` and amounts such as `5,41` starts with a decimal comma in the proposal. You can change the decimal separator in the step **Match columns**.

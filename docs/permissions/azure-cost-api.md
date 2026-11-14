# Azure cost totals: minimum access

An Azure cost totals connection is a quick start. It reads the daily totals by service and by subscription from the Cost Management Query API at a billing scope. It needs no export.

## The one operation

| Operation | Request | Use |
|---|---|---|
| Query | `POST <scope>/providers/Microsoft.CostManagement/query?api-version=2026-06-01` | The test sends one query for the last full UTC day. The fetch sends two queries for each month: the types `ActualCost` and `AmortizedCost`. |

A query only reads data, but it is a POST request. A guard in the tool permits only the query path of the scope of the connection and the fixed body of the query. The guard blocks each other request before it leaves the computer, for example the run of an export.

The Query API has no charge. Azure limits the queries of each scope. The tool sends at most 20 requests in one fetch.

## Roles

Give your account a reader role on the billing scope:

- **Microsoft Customer Agreement.** The role Billing profile reader on the billing profile.
- **Enterprise Agreement.** The role Enterprise Administrator (read only) on the enrollment.

The tool gets a token from `az account get-access-token`. Thus the connection needs a server on `127.0.0.1`.

## Why a billing scope only

The totals of a month must replace the line items of the same billing account, and an export must replace the totals. The FOCUS export gives the billing profile ID (Microsoft Customer Agreement) or the enrollment ID (Enterprise Agreement) as `BillingAccountId`. A subscription scope gives neither ID. Its totals would stay next to the line items of the export and count two times.

## Why not Cost Management Reader

The role Cost Management Reader is a role for subscriptions, resource groups, and management groups. It gives no access to a billing account or a billing profile.

## Steps

The setup helper gives these steps. Settings shows them under "How to give access". `ccd connections setup NAME` prints them.

1. Find the ID of your billing account: `az billing account list --output table`. For a Microsoft Customer Agreement, also find the billing profile: `az billing profile list --account-name ACCOUNT --output table`
2. Give your account a reader role on the billing scope. For a Microsoft Customer Agreement, use Billing profile reader on the billing profile. For an Enterprise Agreement, use Enterprise Administrator (read only).
3. Sign in on this computer: `az login`
4. Test the connection.

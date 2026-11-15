# AWS cost totals: minimum access

An AWS cost totals connection is a quick start. It reads daily cost totals by service and by account from the AWS Cost Explorer API. It needs no export.

## The one operation

| Operation | IAM action | Use |
|---|---|---|
| `GetCostAndUsage` | `ce:GetCostAndUsage` | The test reads the last full UTC day. The fetch reads each watched month with daily totals, grouped by service and by linked account. |

Each request has a fixed shape: the granularity `DAILY`, the metrics `UnblendedCost` and `AmortizedCost`, and the groups `SERVICE` and `LINKED_ACCOUNT`. Only the period and the page token change. A guard in the tool blocks each other operation and each other shape before it leaves the computer.

## The policy

[aws-cost-api.json](aws-cost-api.json) is the IAM policy. It has one action on the resource `*`, because Cost Explorer has no resource-level permission.

The policy has no other `ce:` action. The other actions read other data or change the account, for example `ce:CreateAnomalyMonitor` and `ce:UpdateCostAllocationTagsStatus`. The tool needs none of them.

## Cost

AWS bills each Cost Explorer request, about 0.01 USD. A page of a result counts as a request.

- Each test sends one request.
- One fetch sends at most 20 requests. Each page and each retry counts as a request, because AWS bills each one. A first fetch with 3 months sends about 4 to 8 requests. A daily fetch sends about 2 to 4 requests, so a month of daily fetches costs about 1 USD.
- Each fetch gives the number of requests in its notes.

## Account

Use the management account of your AWS organization. Only its Cost Explorer has the cost of all accounts. In another account, the API gives the cost of that account only.

## Steps

The setup helper gives these steps. Settings shows them under "How to give access". `ccd connections setup NAME` prints them.

1. Sign in to the management account of your AWS organization. Its Cost Explorer has the cost of all accounts.
2. Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data.
3. Give the identity of the tool the policy in `aws-cost-api-policy.json`. For an IAM user, use this command:

   ```sh
   aws iam put-user-policy --user-name USER --policy-name ccd-cost-read --policy-document file://aws-cost-api-policy.json
   ```

4. Set Management account (payer_account_id) to the ID of the management account.
5. Test the connection. Each test request costs about 0.01 USD.

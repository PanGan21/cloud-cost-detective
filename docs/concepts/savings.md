# Savings

Each optimization finding has a savings estimate. An estimate is a range, not one number, because a change seldom saves an exact amount. Application code calculates each estimate with a public formula. A language model never makes or changes an estimate.

Anomaly findings show a cost increase. They never get a savings estimate.

## The parts of an estimate

| Part | Meaning |
|---|---|
| Baseline cost | The current monthly cost of the resource, from your bill. The cost of the last 30 days, scaled to 30.44 days. |
| Low, expected, high | The range of the monthly cost that the change may avoid. |
| Formula | The calculation with each input value and the reason for each fixed factor. |
| Assumptions | The values that the formula uses. Each one has a source: Observed, Your setting, or Default. |
| Price source | Where the price comes from: your bill, your price, the list price in your bill, or the allocated cost. |

The range always obeys low ≤ expected ≤ high ≤ baseline cost. The tool never adds amounts in different currencies.

## Example

`optimize.oversized` on the sample instance `i-web-2`:

```text
baseline_cost = 168.03 USD a month (observed, scaled to 30.44 days)
price ratio = 0.50   (The same family, so the price is linear in the size)
avoidable_expected = 168.03 × (1 − 0.50) = 84.01 USD
avoidable_low = 84.01 × 0.6 = 50.41 USD   (Prices of sizes are not always linear)
avoidable_high = 84.01 USD
```

## Formulas

B is the baseline cost.

| Rule | Expected | Low | High | You can change |
|---|---|---|---|---|
| Idle compute | B × s | B × 0.5 | B | s, "Share of the cost that stops": 100 %, from 50 to 100 % |
| Oversized instances | B × (1 − p) | expected × 0.6 | expected | "Smaller size": 50 %, from 25 to 75 %. "Smaller type": empty. |
| Unattached storage | B | B × (1 − n) | B | n, "Snapshot cost": 50 %, from 0 to 100 % |
| Log retention | B × max(0, 1 − I × T ÷ S) | expected × 0.5 | B × max(0, 1 − I × 7 ÷ S) | T, "Keep logs for": 90 days, from 7 to 3,650 days |
| Idle GPUs | B × h × d | expected × 0.5 | B × h | d, "Idle hours that can stop": 80 %, from 10 to 100 % |
| Inference unit cost | (u1 − u0) × V | expected × 0.5 | expected | Nothing |
| Kubernetes requests | Bc × (1 − rc) + Bm × (1 − rm) | expected × 0.5 | Bc × (1 − Pc) + Bm × (1 − Mm) | m, "Headroom above peak use": 30 %, from 0 to 100 % |

- **Oversized instances.** p is the price ratio of the smaller size. By default, p equals the smaller size, because the price is often linear in the size. When you name a smaller type, the tool finds its price in your bill or in your prices.
- **Log retention.** S is the stored size. I is the daily volume of new logs. T is how long you keep logs.
- **Idle GPUs.** h is the observed share of idle hours.
- **Inference unit cost.** The value u1 is the cost for each request or token in the last 30 days. The value u0 is that cost in the 30 days before. V is the monthly volume.
- **Kubernetes requests.** Bc and Bm are the monthly allocated cost of CPU and memory. Pc is the p95 of the CPU use as a share of the request. Mm is the maximum of the memory use as a share of the request. The new request is the observed share plus the headroom m.

## Change an assumption

On the finding page, under **How we estimated this**, select **Change** next to an assumption. Type a value inside the allowed range and select **Save**. The range, the impact, and the priority update at once. The history gets a line, for example "Changed "Keep logs for" from 90 to 30 days." **Reset** returns to the default.

A change never removes a finding, because the "Minimum savings" limit uses the default values.

## Your prices

A savings estimate uses the unit rate of your bill. When the bill has no unit rate for a type, add your own price. In the browser, use **Settings**, **Prices**, **Add price**. From the command line:

```bash
ccd prices add --provider AWS --sku m7i.large --unit Hrs --amount 0.1008 --currency USD --region us-east-1
ccd prices list
ccd prices delete ID
```

A price applies when the provider, the SKU or type, the unit, and the currency match. A price with a region wins over a price with no region. A price in another currency never applies. Each change starts an analysis run.

## Potential savings total

The Findings screen and the reports show a total for each currency, for example "Potential savings: 506.51–1,258.18 USD a month". The total:

- counts only open, active findings with an estimate,
- counts each resource one time, with its largest estimate,
- gives the number of findings with no estimate, for example "3 findings are not estimated."

A node can have an Idle compute or Oversized instances finding while its workloads have Kubernetes requests findings. The total can then count the same money two times. The line then adds "Node and workload savings can overlap."

## Measured savings

After you mark a finding as resolved, the tool measures the real change in cost:

1. The "before" window is the 30 days before the resolve date.
2. The "after" window is the 30 days from 7 days after the resolve date. The 7 days let the change take effect.
3. Until the data covers the after window, the finding says, for example, "Measured savings need complete data up to Dec 6, 2026."
4. The result is (cost before − cost after) ÷ 30 × 30.44. The tool also gives the result for each unit of usage, for example the cost for each hour.
5. Caveats lower the confidence, for example "Usage grew 12 % in the same period".

The UI shows measured savings with the label "measured". It never shows potential savings as measured savings. **Reopen** or **Undo** of the resolve deletes the measurement.

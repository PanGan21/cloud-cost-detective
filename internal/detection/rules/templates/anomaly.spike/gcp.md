## Investigate
- In the Cloud Billing reports, filter on {{.Subject}} and {{.Account}}, group by SKU, and select daily values.
- Look in Cloud Audit Logs for changes just before the event.
- Ask the owner of {{.Account}} if a release, a test, or a batch job ran on these days.
## Change
- If the cost is not expected, stop or limit the workload that made it.
- Add a budget with alert thresholds in Cloud Billing for {{.Subject}}.

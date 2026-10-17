## Investigate
- In AWS Cost Explorer, filter on {{.Subject}} and account {{.Account}}, select daily granularity, and group by usage type.
- Look in AWS CloudTrail for changes in {{.Account}} just before the event.
- Ask the owner of {{.Account}} if a release, a test, or a batch job ran on these days.
## Change
- If the cost is not expected, stop or limit the workload that made it.
- Add an AWS Budgets alert or an AWS Cost Anomaly Detection monitor for {{.Subject}}.

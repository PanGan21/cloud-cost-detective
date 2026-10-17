## Investigate
- Open the daily cost of {{.Name}} for the event days and find the resources or SKUs with the largest increase.
- Ask the owner of {{.Account}} if a release, a test, a data backfill, or a batch job ran on these days.
- Look for retries, loops, or a traffic increase in the logs of the workload.
## Change
- If the cost is not expected, stop or limit the workload that made it.
- Add a budget alert for {{.Subject}} in {{.Account}}, so that the next spike shows at once.

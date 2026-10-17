## Investigate
- In Azure Cost Management, open Cost analysis for {{.Account}}, filter on {{.Subject}}, select daily costs, and group by meter.
- Look in the Azure Activity log for changes just before the event.
- Ask the owner of {{.Account}} if a release, a test, or a batch job ran on these days.
## Change
- If the cost is not expected, stop or limit the workload that made it.
- Add a budget with an alert in Azure Cost Management for {{.Subject}}.

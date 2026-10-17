## Investigate
- In AWS Cost Explorer, filter on usage type {{.Subject}} in account {{.Account}}, show usage quantity, and group by resource.
- Look at the CloudWatch metrics of the resources for the same days.
- Ask the owner of {{.Account}} if traffic, jobs, or data volume grew on these days.
## Change
- If the usage is not expected, stop or limit the workload that made it.
- Add a CloudWatch alarm or an AWS Budgets usage alert for {{.Subject}}.

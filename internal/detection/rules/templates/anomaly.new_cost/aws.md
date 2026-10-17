## Investigate
- In AWS Cost Explorer, filter on {{.Subject}} and account {{.Account}} and group by resource or usage type.
- Look in AWS CloudTrail for the create events of the new resources, to find who started them.
- Look at the tags of the new costs to find the team that owns them.
## Change
- If nobody needs it, delete the new resources.
- If it is needed, add cost allocation tags and an AWS Budgets alert.

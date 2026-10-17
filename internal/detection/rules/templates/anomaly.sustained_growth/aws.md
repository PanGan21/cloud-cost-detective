## Investigate
- In AWS Cost Explorer, filter on {{.Subject}} in {{.Account}}, select weekly values, and group by usage type.
- For Amazon S3, use S3 Storage Lens to find the buckets and prefixes that grow.
- For CloudWatch Logs, look at the retention setting of each log group.
## Change
- Add an S3 Lifecycle rule that expires or transitions old objects.
- Set a retention period on CloudWatch log groups with "Never expire".

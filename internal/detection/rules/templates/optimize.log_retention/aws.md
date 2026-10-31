## Investigate
- For a log group, open {{.Subject}} in Amazon CloudWatch Logs and check its retention setting.
- For an S3 bucket, use S3 Storage Lens to find the oldest prefixes in {{.Subject}}.
- Ask the owner of {{.Subject}} if old logs are still read.
## Change
- Set a retention period on the log group, or add an S3 Lifecycle rule that expires old objects.
- Move old logs that must stay to S3 Glacier.

## Investigate
- For a log bucket, check the retention setting of {{.Subject}} in Cloud Logging.
- For a Cloud Storage bucket, find the oldest objects in {{.Subject}}.
- Ask the owner of {{.Subject}} if old logs are still read.
## Change
- Set the retention of the log bucket, or add an Object Lifecycle rule that deletes old objects.
- Move old logs that must stay to the Archive storage class.

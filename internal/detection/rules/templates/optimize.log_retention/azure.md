## Investigate
- For a Log Analytics workspace, check the retention setting of {{.Subject}}.
- For a storage account, find the oldest blobs in {{.Subject}}.
- Ask the owner of {{.Subject}} if old logs are still read.
## Change
- Set the data retention of the workspace, or add a lifecycle management rule that deletes old blobs.
- Move old logs that must stay to the archive tier.

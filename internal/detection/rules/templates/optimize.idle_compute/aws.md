## Investigate
- In Amazon CloudWatch, open the CPUUtilization and the network metrics of {{.Subject}} for the last 30 days.
- In AWS Compute Optimizer, check the finding for {{.Subject}}.
- Check the target groups and the Route 53 records that point to {{.Subject}}.
## Change
- Stop the instance {{.Subject}} for a few days, and make sure that nothing fails.
- Then create an AMI as a backup and terminate the instance.

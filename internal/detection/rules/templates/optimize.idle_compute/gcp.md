## Investigate
- In Cloud Monitoring, open the CPU utilization of {{.Subject}} for the last 30 days.
- In Recommender, check the idle VM recommendations for {{.Subject}}.
- Check the load balancers and the DNS records that point to {{.Subject}}.
## Change
- Stop the VM {{.Subject}} for a few days, and make sure that nothing fails.
- Then create a snapshot of its disks and delete the VM.

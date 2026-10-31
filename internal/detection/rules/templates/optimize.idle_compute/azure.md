## Investigate
- In Azure Monitor, open the Percentage CPU metric of {{.Subject}} for the last 30 days.
- In Azure Advisor, check the cost recommendations for {{.Subject}}.
- Check the load balancers and the DNS records that point to {{.Subject}}.
## Change
- Stop and deallocate the virtual machine {{.Subject}} for a few days, and make sure that nothing fails.
- Then delete the virtual machine and the disks that you do not need.

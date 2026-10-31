## Investigate
- Open the metrics of {{.Subject}} and check the CPU and the memory use of the last 30 days.
- Ask the owner of {{.Subject}} if a service or a scheduled job still uses the server.
- Check if a load balancer, a DNS record, or another server points to {{.Subject}}.
## Change
- Stop {{.Subject}} for a few days, and make sure that nothing fails.
- Then delete the server, or make it smaller if a small service must stay.

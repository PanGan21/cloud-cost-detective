## Investigate
- In Amazon CloudWatch, open the CPUUtilization of {{.Subject}} for the last 30 days. Install the CloudWatch agent for memory metrics.
- In AWS Compute Optimizer, check the recommended instance type for {{.Subject}}.
- Find the next smaller size of the same instance family, and its price.
## Change
- Stop {{.Subject}}, change the instance type, and start it again in a maintenance window.
- Watch the CPU, the memory, and the response times for one week after the change.

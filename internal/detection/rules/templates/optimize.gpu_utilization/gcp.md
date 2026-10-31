## Investigate
- In Cloud Monitoring, open the GPU utilization of {{.Subject}}.
- Ask the owner of {{.Subject}} which jobs use the GPU, and when they run.
## Change
- Use an instance schedule or the GKE cluster autoscaler to scale the GPU nodes to zero when no job waits.
- Stop {{.Subject}} in the idle hours.

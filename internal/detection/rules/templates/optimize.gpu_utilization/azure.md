## Investigate
- In Azure Monitor, open the GPU utilization of {{.Subject}}.
- Ask the owner of {{.Subject}} which jobs use the GPU, and when they run.
## Change
- Use a scale set schedule or the cluster autoscaler to scale the GPU nodes to zero when no job waits.
- Stop and deallocate {{.Subject}} in the idle hours.

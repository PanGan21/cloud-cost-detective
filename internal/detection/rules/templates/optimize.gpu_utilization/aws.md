## Investigate
- In Amazon CloudWatch, open the GPU utilization of {{.Subject}} from the NVIDIA DCGM exporter or the CloudWatch agent.
- Ask the owner of {{.Subject}} which jobs use the GPU, and when they run.
## Change
- Use an EC2 Auto Scaling schedule or a Karpenter node pool that scales the GPU nodes to zero when no job waits.
- Stop {{.Subject}} in the idle hours.

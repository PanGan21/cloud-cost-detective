## Investigate
- Open the CPU and the memory use of the pods of {{.Short}} for the last 30 days, and find the peaks that the workload must handle.
- Ask the owner of {{.Short}} about the load that the workload must handle, for example at the end of a month.
## Change
- {{if .CPUShare}}Set the CPU request of each pod of {{.Short}} to about {{.CPUShare}} of its current value.{{end}}
- {{if .MemoryShare}}Set the memory request of each pod of {{.Short}} to about {{.MemoryShare}} of its current value.{{end}}
- Watch the CPU throttling, the memory use, and the restarts of the pods of {{.Short}} for one week after the change.

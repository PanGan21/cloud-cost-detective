package main

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
)

func newJobsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "jobs",
		Short: "Show or cancel jobs",
		Args:  cobra.NoArgs,
		RunE:  listJobs,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List jobs, newest first",
		Args:  cobra.NoArgs,
		RunE:  listJobs,
	}, &cobra.Command{
		Use:   "cancel ID",
		Short: "Cancel a job. A cancelled job writes nothing.",
		Args:  cobra.ExactArgs(1),
		RunE:  cancelJob,
	})
	return cmd
}

func listJobs(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.JobList
		if err := c.do(cmd.Context(), http.MethodGet, "/jobs", nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "ID\tKIND\tSTATUS\tPROGRESS\tCREATED\tMESSAGE")
		for _, j := range list.Jobs {
			msg := j.Message
			if j.Error != nil {
				msg = j.Error.Detail
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%d %%\t%s\t%s\n", j.ID, j.Kind, j.Status, j.Progress, localTime(j.CreatedAt, zone), msg)
		}
		return t.Flush()
	})
}

func cancelJob(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var j api.Job
		if err := c.do(cmd.Context(), http.MethodPost, "/jobs/"+args[0]+"/cancel", nil, &j); err != nil {
			return missingID(err, "ccd jobs")
		}
		if flagJSON(cmd) {
			return printJSON(cmd, j)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Asked job %s to stop. A cancelled job writes nothing.\n", j.ID)
		return nil
	})
}

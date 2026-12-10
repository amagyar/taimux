package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
	"github.com/spf13/cobra"
)

func newJobCmd(rootOpts *rootOptions) *cobra.Command {
	root := &cobra.Command{Use: "job", Short: "Submit and observe durable session commands"}
	root.Long = "Submit and observe durable session commands. Reads default to 64 KiB (maximum 1 MiB); runtime.max_output_bytes defaults to 256 MiB per job. Observer timeout and disconnect preserve accepted jobs."
	shorts := map[string]string{
		"submit": "Submit a durable command job in a session's stateful shell",
		"status": "Inspect the current state and exit status of a durable job",
		"output": "Read paginated UTF-8 output from a durable job",
		"wait":   "Wait for a durable job to complete (0 waits indefinitely)",
		"cancel": "Send Ctrl+C to cancel a running durable job",
	}
	for _, operation := range []string{"submit", "status", "output", "wait", "cancel"} {
		operation := operation
		var format string
		var offset int64
		var limit int
		var timeout time.Duration
		usage := operation + " <job-id>"
		args := cobra.ExactArgs(1)
		if operation == "submit" {
			usage = "submit <name> <command>"
			args = cobra.ExactArgs(2)
		}
		cmd := &cobra.Command{Use: usage, Short: shorts[operation], Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			service := app.New(client, cfg.Runtime.MaxOutputBytes)
			var result any
			switch operation {
			case "submit":
				result, err = service.Submit(cmd.Context(), app.SubmitOptions{Session: args[0], Command: args[1]})
			case "status":
				result, err = service.Status(cmd.Context(), args[0])
			case "output":
				result, err = service.Output(cmd.Context(), args[0], app.OutputOptions{Offset: offset, Limit: limit})
			case "wait":
				result, err = service.WaitJob(cmd.Context(), args[0], timeout)
			case "cancel":
				result, err = service.Cancel(cmd.Context(), args[0])
			}
			if job, ok := result.(*app.Job); ok && job == nil {
				result = nil
			}
			if page, ok := result.(*app.JobOutput); ok && page == nil {
				result = nil
			}
			if err != nil && strings.EqualFold(format, "json") {
				outputApplicationError(cmd, format, err)
				return err
			}
			if strings.EqualFold(format, "text") {
				if page, ok := result.(*app.JobOutput); ok && page != nil {
					_, _ = fmt.Fprint(cmd.OutOrStdout(), page.Text)
				} else if job, ok := result.(*app.Job); ok && job != nil {
					line := fmt.Sprintf("%s\t%s", job.ID, job.State)
					if job.ExitCode != nil {
						line += fmt.Sprintf("\texit=%d", *job.ExitCode)
					}
					if job.Reason != "" {
						line += fmt.Sprintf("\treason=%s", job.Reason)
					}
					if job.OutputIncomplete {
						line += "\toutput_incomplete=true"
					}
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), line)
				}
			} else if result != nil {
				_ = encodeCLIJSON(cmd.OutOrStdout(), result, false)
			}
			return err
		}}
		cmd.Flags().StringVar(&format, "format", "json", "Output format (json, text)")
		if operation == "output" {
			cmd.Flags().Int64Var(&offset, "offset", 0, "Raw stream byte offset returned by the previous read")
			cmd.Flags().IntVar(&limit, "limit", app.DefaultReadLimit, "Response text byte budget (maximum 1048576)")
		}
		if operation == "wait" {
			cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "Observer timeout; the job continues (0 waits indefinitely)")
		}
		root.AddCommand(cmd)
	}
	return root
}

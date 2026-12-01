package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/adev/taimux/internal/app"
	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/tmux"
	"github.com/spf13/cobra"
)

func newJobCmd(rootOpts *rootOptions) *cobra.Command {
	root := &cobra.Command{Use: "job", Short: "Submit and observe durable session commands"}
	root.Long = "Submit and observe durable session commands. Reads default to 64 KiB (maximum 1 MiB); runtime.max_output_bytes defaults to 256 MiB per job. Observer timeout and disconnect preserve accepted jobs."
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
		cmd := &cobra.Command{Use: usage, Short: "Durable job " + operation, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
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
			if err != nil && !strings.EqualFold(format, "text") {
				var appErr *app.Error
				if errors.As(err, &appErr) {
					_ = json.NewEncoder(cmd.OutOrStdout()).Encode(appErr)
					return err
				}
			}
			if strings.EqualFold(format, "text") {
				if page, ok := result.(*app.JobOutput); ok && page != nil {
					_, _ = fmt.Fprint(cmd.OutOrStdout(), page.Text)
				} else if job, ok := result.(*app.Job); ok && job != nil {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", job.ID, job.State)
				}
			} else if result != nil {
				_ = json.NewEncoder(cmd.OutOrStdout()).Encode(result)
			} else if err != nil {
				var appErr *app.Error
				if errors.As(err, &appErr) {
					_ = json.NewEncoder(cmd.OutOrStdout()).Encode(appErr)
				}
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

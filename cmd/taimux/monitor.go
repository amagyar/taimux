package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/monitor"
	"github.com/amagyar/taimux/internal/tmux"
)

func newTopCmd(rootOpts *rootOptions) *cobra.Command {
	var interval time.Duration

	cmd := &cobra.Command{
		Use:     "top",
		Aliases: []string{"monitor"},
		Short:   "Launch the live unified session monitoring board across taimux namespaces",
		Long: "Launch a read-only-by-default terminal monitoring board showing active taimux sessions across all local namespaces (or a single namespace when --socket is explicitly passed), with live ANSI previews, protection badges, durable job status, events, watch/attach handoff, and Ctrl+K emergency kill.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if interval < 100*time.Millisecond {
				return fmt.Errorf("invalid --interval %v: must be at least 100ms", interval)
			}
			inFile, okIn := cmd.InOrStdin().(*os.File)
			outFile, okOut := cmd.OutOrStdout().(*os.File)
			if !okIn || !okOut || !monitor.IsTTY(inFile) || !monitor.IsTTY(outFile) {
				return fmt.Errorf("taimux top requires an interactive terminal (TTY)")
			}

			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}

			// Default to all local namespaces unless --socket was explicitly passed.
			explicitNS := ""
			if rootOpts != nil && strings.TrimSpace(rootOpts.socket) != "" {
				explicitNS = strings.TrimSpace(rootOpts.socket)
			}

			collector := monitor.NewCollector(monitor.CollectorOptions{
				ExplicitNamespace: explicitNS,
				DefaultNamespace:  cfg.Tmux.Socket,
				TmuxBinary:        cfg.Tmux.Binary,
			})

			return monitor.Run(cmd.Context(), monitor.RunOptions{
				Stdin:             inFile,
				Stdout:            outFile,
				Collector:         collector,
				ExplicitNamespace: explicitNS,
				Interval:          interval,
				AttachFunc: func(namespace, name string, watch bool) error {
					client, err := tmux.NewClient(cfg.Tmux.Binary, namespace)
					if err != nil {
						return err
					}
					return client.Attach(cmd.Context(), tmux.AttachOptions{
						Name:   name,
						Watch:  watch,
						Stdin:  inFile,
						Stdout: outFile,
						Stderr: cmd.ErrOrStderr(),
					})
				},
				KillFunc: func(killCtx context.Context, namespace, name, id string) error {
					client, err := tmux.NewClient(cfg.Tmux.Binary, namespace)
					if err != nil {
						return err
					}
					service := app.NewWithConfig(client, cfg)
					return service.KillByID(killCtx, name, id)
				},
			})
		},
	}

	cmd.Flags().DurationVar(&interval, "interval", monitor.DefaultRefreshInterval, "Refresh interval for live session polling (minimum 100ms)")
	return cmd
}

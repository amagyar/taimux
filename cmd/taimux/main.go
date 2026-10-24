package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/mcp"
	"github.com/adev/taimux/internal/render"
	"github.com/adev/taimux/internal/sandbox"
	"github.com/adev/taimux/internal/tmux"
)

// ExitCodeError carries a non-zero exit status from `taimux exec`.
type ExitCodeError struct {
	Code int
}

func (e *ExitCodeError) Error() string {
	return fmt.Sprintf("command exited with status %d", e.Code)
}

type rootOptions struct {
	socket  string
	tmuxBin string
}

func newRootCmd() *cobra.Command {
	var opts rootOptions

	cmd := &cobra.Command{
		Use:           "taimux",
		Short:         "Agent-ergonomic terminal multiplexer powered by tmux",
		Long:          "taimux wraps an isolated tmux server with synchronous execution, TUI settle detection, fast native PNG screenshots, watch mode, and sandboxing.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.PersistentFlags().StringVar(&opts.socket, "socket", "", "Isolated tmux socket name (default \"taimux\")")
	cmd.PersistentFlags().StringVar(&opts.tmuxBin, "tmux-bin", "", "Path to tmux binary (default resolved from $PATH)")

	cmd.AddCommand(
		newStartCmd(&opts),
		newLsCmd(&opts),
		newKillCmd(&opts),
		newAttachCmd(&opts),
		newDoctorCmd(&opts),
		newExecCmd(&opts),
		newSendCmd(&opts),
		newCaptureCmd(&opts),
		newMCPCmd(&opts),
	)

	return cmd
}

func loadConfig(opts *rootOptions, extra config.Overrides) (config.Config, string, error) {
	wd, err := os.Getwd()
	if err != nil {
		wd = "."
	}
	if opts != nil {
		if opts.socket != "" {
			extra.TmuxSocket = &opts.socket
		}
		if opts.tmuxBin != "" {
			extra.TmuxBinary = &opts.tmuxBin
		}
	}
	cfg, err := config.Load(wd, &extra)
	return cfg, wd, err
}

func newStartCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		cols          int
		rows          int
		cmdStr        string
		workDir       string
		sandboxEnable bool
		sandboxDriver string
		format        string
	)

	cmd := &cobra.Command{
		Use:   "start <name> [-- command...]",
		Short: "Start an isolated taimux session with manual viewport geometry",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			var overrides config.Overrides
			if cmd.Flags().Changed("cols") {
				overrides.Cols = &cols
			}
			if cmd.Flags().Changed("rows") {
				overrides.Rows = &rows
			}
			if cmd.Flags().Changed("sandbox") {
				overrides.SandboxEnabled = &sandboxEnable
			}
			if cmd.Flags().Changed("sandbox-driver") {
				overrides.SandboxDriver = &sandboxDriver
			}

			cfg, wd, err := loadConfig(rootOpts, overrides)
			if err != nil {
				return err
			}
			if workDir == "" {
				workDir = wd
			}

			var sessionCmd []string
			if cmdStr != "" {
				sessionCmd = []string{"/bin/sh", "-c", cmdStr}
			} else if len(args) > 1 {
				sessionCmd = args[1:]
			}

			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}

			policy := sandbox.PolicyFromConfig(cfg.Sandbox, workDir)
			info, err := client.Start(cmd.Context(), tmux.StartOptions{
				Name:          name,
				Cols:          cfg.Viewport.Cols,
				Rows:          cfg.Viewport.Rows,
				WorkDir:       workDir,
				Command:       sessionCmd,
				SandboxPolicy: policy,
			})
			if err != nil {
				return err
			}

			if strings.EqualFold(format, "json") {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(info)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Started session %q (%dx%d)\n", info.Name, info.Cols, info.Rows)
			return err
		},
	}

	cmd.Flags().IntVar(&cols, "cols", 120, "Terminal width in columns")
	cmd.Flags().IntVar(&rows, "rows", 36, "Terminal height in rows")
	cmd.Flags().StringVar(&cmdStr, "cmd", "", "Shell command to run inside the session")
	cmd.Flags().StringVarP(&workDir, "workdir", "C", "", "Working directory for the session")
	cmd.Flags().BoolVar(&sandboxEnable, "sandbox", false, "Enable process sandboxing for the session")
	cmd.Flags().StringVar(&sandboxDriver, "sandbox-driver", "", "Sandbox driver (auto, seatbelt, bwrap, docker, custom, none)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newLsCmd(rootOpts *rootOptions) *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List active taimux sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}
			sessions, err := client.List(cmd.Context())
			if err != nil {
				return err
			}

			if strings.EqualFold(format, "json") {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(sessions)
			}

			if len(sessions) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No active taimux sessions.")
				return err
			}

			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tVIEWPORT\tCOMMAND\tCREATED")
			for _, s := range sessions {
				_, _ = fmt.Fprintf(tw, "%s\t%dx%d\t%s\t%s\n",
					s.Name, s.Cols, s.Rows, s.ForegroundCommand, s.CreatedAt.Format("2006-01-02T15:04:05Z"))
			}
			return tw.Flush()
		},
	}

	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newKillCmd(rootOpts *rootOptions) *cobra.Command {
	var all bool

	cmd := &cobra.Command{
		Use:   "kill [<name>]",
		Short: "Terminate a named session or all sessions (--all)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !all && len(args) == 0 {
				return fmt.Errorf("specify a session name or --all")
			}
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}

			if all {
				if err := client.KillAll(cmd.Context()); err != nil {
					return err
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "Killed all taimux sessions.")
				return err
			}

			name := args[0]
			if err := client.Kill(cmd.Context(), name); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Killed session %q.\n", name)
			return err
		},
	}

	cmd.Flags().BoolVarP(&all, "all", "a", false, "Kill all active taimux sessions")
	return cmd
}

func newAttachCmd(rootOpts *rootOptions) *cobra.Command {
	var watch bool

	cmd := &cobra.Command{
		Use:   "attach <name>",
		Short: "Attach to a session interactively or in read-only watch mode (-w)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}
			return client.Attach(cmd.Context(), tmux.AttachOptions{
				Name:   args[0],
				Watch:  watch,
				Stdin:  cmd.InOrStdin(),
				Stdout: cmd.OutOrStdout(),
				Stderr: cmd.ErrOrStderr(),
			})
		},
	}

	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "Attach in read-only, size-locked watch mode with HUD and Ctrl+K emergency kill")
	return cmd
}

func newExecCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		timeout       time.Duration
		killOnTimeout bool
		format        string
	)

	cmd := &cobra.Command{
		Use:   "exec <name> <command>",
		Short: "Execute a shell command synchronously in a session and return isolated output and exit code",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session := args[0]
			command := args[1]

			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}

			res, execErr := client.Exec(cmd.Context(), tmux.ExecOptions{
				Session:       session,
				Command:       command,
				Timeout:       timeout,
				KillOnTimeout: killOnTimeout,
			})

			if strings.EqualFold(format, "json") && res != nil {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				_ = enc.Encode(res)
				return execErr
			}

			if res != nil && res.Output != "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Output)
			}
			if execErr != nil {
				return execErr
			}
			if res != nil && res.ExitCode != 0 {
				return &ExitCodeError{Code: res.ExitCode}
			}
			return nil
		},
	}

	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "Maximum duration to wait for command completion")
	cmd.Flags().BoolVar(&killOnTimeout, "kill-on-timeout", false, "Send Ctrl+C to the pane if the command times out")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newSendCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		enter      bool
		settle     time.Duration
		waitFor    string
		timeout    time.Duration
		screenshot string
		ruler      bool
		format     string
	)

	cmd := &cobra.Command{
		Use:   "send <name> <keys...>",
		Short: "Send keystrokes to a TUI/REPL session and optionally wait for settle or regex match",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			session := args[0]
			keys := args[1:]

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}

			res, sendErr := client.Send(cmd.Context(), tmux.SendOptions{
				Session: session,
				Keys:    keys,
				Enter:   enter,
				Settle:  settle,
				WaitFor: waitFor,
				Timeout: timeout,
			})
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot); err != nil && sendErr == nil {
					sendErr = err
				}
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && sendErr == nil {
				sendErr = err
			}
			return sendErr
		},
	}

	cmd.Flags().BoolVar(&enter, "enter", false, "Append Enter keystroke after sending keys")
	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration (e.g. 250ms)")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle or --wait-for")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newCaptureCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		settle     time.Duration
		waitFor    string
		timeout    time.Duration
		screenshot string
		ruler      bool
		format     string
	)

	cmd := &cobra.Command{
		Use:   "capture <name>",
		Short: "Capture visible viewport text, cursor coordinates, metadata, and optional PNG screenshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			session := args[0]

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}

			res, capErr := client.Capture(cmd.Context(), tmux.CaptureOptions{
				Session:     session,
				IncludeANSI: screenshot != "",
				Settle:      settle,
				WaitFor:     waitFor,
				Timeout:     timeout,
			})
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot); err != nil && capErr == nil {
					capErr = err
				}
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && capErr == nil {
				capErr = err
			}
			return capErr
		},
	}

	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle or --wait-for")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

var screenshotHook func(cfg config.Config, res *tmux.CaptureResult, targetPath string) (string, error)

func maybeRenderScreenshot(cfg config.Config, res *tmux.CaptureResult, screenshotArg string) error {
	if screenshotHook != nil {
		outPath, err := screenshotHook(cfg, res, screenshotArg)
		if err != nil {
			return err
		}
		res.ScreenshotPath = outPath
		return nil
	}
	ansiText := res.ANSI
	if ansiText == "" {
		ansiText = res.Text
	}
	outPath, _, err := render.SaveScreenshot(render.RasterOptions{
		Session:       res.Session,
		ANSI:          ansiText,
		Cols:          res.Cols,
		Rows:          res.Rows,
		CursorX:       res.CursorX,
		CursorY:       res.CursorY,
		CursorVisible: res.CursorVisible,
		ShowCursor:    cfg.Screenshot.ShowCursor,
		Ruler:         cfg.Screenshot.Ruler,
		Font:          cfg.Screenshot.Font,
		FontSize:      cfg.Screenshot.FontSize,
		Theme:         cfg.Screenshot.Theme,
		OutputDir:     cfg.Screenshot.OutputDir,
	}, screenshotArg)
	if err != nil {
		return err
	}
	res.ScreenshotPath = outPath
	return nil
}

func outputCaptureResult(cmd *cobra.Command, res *tmux.CaptureResult, format string) error {
	if res == nil {
		return nil
	}
	if strings.EqualFold(format, "json") {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), res.Text)
	return err
}

// DoctorReport holds diagnostic results for `taimux doctor`.
type DoctorReport struct {
	TmuxBinary       string   `json:"tmux_binary"`
	TmuxVersion      string   `json:"tmux_version"`
	Socket           string   `json:"socket"`
	SandboxDriver    string   `json:"sandbox_driver"`
	SandboxAvailable bool     `json:"sandbox_available"`
	DiscoveredFonts  []string `json:"discovered_fonts"`
	EmbeddedFallback bool     `json:"embedded_fallback"`
}

func newDoctorCmd(rootOpts *rootOptions) *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Verify tmux installation, font resolution chain, and sandbox availability",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}

			bin, ver, err := tmux.ResolveBinary(cfg.Tmux.Binary)
			if err != nil {
				return fmt.Errorf("tmux check failed: %w", err)
			}

			drvName := cfg.Sandbox.Driver
			if drvName == "" {
				drvName = "auto"
			}
			drv, drvErr := sandbox.ResolveDriver(drvName, runtime.GOOS)
			drvAvail := false
			resolvedDrvName := drvName
			if drvErr == nil && drv != nil {
				resolvedDrvName = drv.Name()
				drvAvail = drv.Available()
			}

			fonts := render.DiscoverLocalNerdFonts()
			report := DoctorReport{
				TmuxBinary:       bin,
				TmuxVersion:      ver,
				Socket:           cfg.Tmux.Socket,
				SandboxDriver:    resolvedDrvName,
				SandboxAvailable: drvAvail,
				DiscoveredFonts:  fonts,
				EmbeddedFallback: true,
			}

			if strings.EqualFold(format, "json") {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(report)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "tmux binary:       %s (%s)\n", report.TmuxBinary, report.TmuxVersion)
			_, _ = fmt.Fprintf(out, "tmux socket:       %s\n", report.Socket)
			_, _ = fmt.Fprintf(out, "sandbox driver:    %s (available: %v)\n", report.SandboxDriver, report.SandboxAvailable)
			_, _ = fmt.Fprintf(out, "local nerd fonts:  %d discovered\n", len(report.DiscoveredFonts))
			_, _ = fmt.Fprintf(out, "embedded fallback: enabled (procedural primitives + embedded symbol fallback)\n")
			return nil
		},
	}

	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newMCPCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Start the stdio Model Context Protocol (MCP) server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				return err
			}
			srv := mcp.NewServer(cfg, client)
			return srv.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	return cmd
}

func main() {
	if err := newRootCmd().ExecuteContext(context.Background()); err != nil {
		var exitErr *ExitCodeError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

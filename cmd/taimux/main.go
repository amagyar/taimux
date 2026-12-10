package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/mcp"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
	"github.com/amagyar/taimux/internal/version"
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
	errOut  io.Writer
}

func newRootCmd() *cobra.Command {
	var opts rootOptions

	cmd := &cobra.Command{
		Use:           "taimux",
		Short:         "Agent-ergonomic terminal multiplexer powered by tmux",
		Long:          "taimux wraps an isolated tmux server with synchronous execution, durable command jobs, TUI key/mouse interaction and settle detection, fast native PNG screenshots, flight recording/replay, live session monitoring (top), watch mode, project trust, sandboxing, and a stdio MCP server.",
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			opts.errOut = cmd.ErrOrStderr()
		},
	}
	cmd.SetVersionTemplate(version.String() + "\n")

	cmd.PersistentFlags().StringVar(&opts.socket, "socket", "", "Logical taimux session namespace (default \"taimux\")")
	cmd.PersistentFlags().StringVar(&opts.tmuxBin, "tmux-bin", "", "Path to tmux binary (default resolved from $PATH)")

	cmd.AddCommand(
		newStartCmd(&opts),
		newLsCmd(&opts),
		newTopCmd(&opts),
		newKillCmd(&opts),
		newAttachCmd(&opts),
		newDoctorCmd(&opts),
		newTrustCmd(),
		newExecCmd(&opts),
		newResizeCmd(&opts),
		newJobCmd(&opts),
		newSendCmd(&opts),
		newClickCmd(&opts),
		newScrollCmd(&opts),
		newWaitCmd(&opts),
		newCaptureCmd(&opts),
		newLogCmd(&opts),
		newReplayCmd(&opts),
		newVersionCmd(),
		newMCPCmd(&opts),
		newRecordDaemonCmd(&opts),
		newWatchKillCmd(&opts),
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
	if err == nil && cfg.Provenance.ProjectIgnored && opts != nil && opts.errOut != nil {
		_, _ = fmt.Fprintf(opts.errOut, "taimux: ignoring untrusted project config %s; run 'taimux trust %s' to allow\n", cfg.Provenance.ProjectPath, cfg.Provenance.ProjectDir)
	}
	return cfg, wd, err
}

func newTrustCmd() *cobra.Command {
	var (
		revoke bool
		list   bool
		format string
	)

	cmd := &cobra.Command{
		Use:   "trust [dir]",
		Short: "Manage trusted project directories allowed to load local .taimux.yaml overrides",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			if list {
				if revoke || len(args) > 0 {
					err := &app.Error{Code: "invalid_argument", Message: "trust: --list cannot be combined with --revoke or a directory argument"}
					outputApplicationError(cmd, format, err)
					return err
				}
				dirs, err := config.ListTrustedDirs()
				if err != nil {
					outputApplicationError(cmd, format, err)
					return err
				}
				if strings.EqualFold(format, "json") {
					return encodeCLIJSON(cmd.OutOrStdout(), dirs, true)
				}
				if len(dirs) == 0 {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "No trusted directories.")
					return err
				}
				for _, d := range dirs {
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), d); err != nil {
						return err
					}
				}
				return nil
			}

			target := "."
			if len(args) == 1 {
				target = args[0]
			}
			if revoke {
				canon, removed, err := config.RevokeTrustDir(target)
				if err != nil {
					outputApplicationError(cmd, format, err)
					return err
				}
				if strings.EqualFold(format, "json") {
					return encodeCLIJSON(cmd.OutOrStdout(), map[string]any{
						"dir":     canon,
						"trusted": false,
						"removed": removed,
					}, false)
				}
				if removed {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Revoked trust for %s\n", canon)
				} else {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Directory was not trusted: %s\n", canon)
				}
				return err
			}

			canon, err := config.TrustDir(target)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), map[string]any{
					"dir":     canon,
					"trusted": true,
				}, false)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Trusted directory %s\n", canon)
			return err
		},
	}

	cmd.Flags().BoolVar(&revoke, "revoke", false, "Revoke trust for the directory")
	cmd.Flags().BoolVar(&list, "list", false, "List all trusted directories")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newStartCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		cols               int
		rows               int
		cmdStr             string
		workDir            string
		sandboxEnable      bool
		sandboxContainment string
		sandboxEngine      string
		sandboxImage       string
		sandboxDriver      string
		recordEnable       bool
		recordDir          string
		keep               bool
		requireWatcher     bool
		format             string
	)

	cmd := &cobra.Command{
		Use:   "start <name> [-- command...]",
		Short: "Start an isolated taimux session with manual viewport geometry",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			name := args[0]
			if cmdStr != "" && len(args) > 1 {
				err := &app.Error{Code: "invalid_argument", Message: "start: cannot combine --cmd with positional command arguments"}
				outputApplicationError(cmd, format, err)
				return err
			}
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
			if cmd.Flags().Changed("containment") {
				overrides.SandboxContainment = &sandboxContainment
			}
			if cmd.Flags().Changed("sandbox-engine") {
				overrides.SandboxEngine = &sandboxEngine
			}
			if cmd.Flags().Changed("sandbox-image") {
				overrides.SandboxImage = &sandboxImage
			}
			if cmd.Flags().Changed("sandbox-driver") {
				overrides.SandboxDriver = &sandboxDriver
			}
			if cmd.Flags().Changed("record") {
				overrides.RecordingEnabled = &recordEnable
			}
			if cmd.Flags().Changed("record-dir") {
				overrides.RecordingDir = &recordDir
			}

			cfg, wd, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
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
				outputApplicationError(cmd, format, err)
				return err
			}

			policy := sandbox.PolicyFromConfig(cfg.Sandbox, workDir)
			info, err := app.NewWithConfig(client, cfg).Start(cmd.Context(), tmux.StartOptions{
				Name:           name,
				Cols:           cfg.Viewport.Cols,
				Rows:           cfg.Viewport.Rows,
				WorkDir:        workDir,
				Command:        sessionCmd,
				Keep:           keep,
				RequireWatcher: requireWatcher,
				SandboxPolicy:  policy,
			})
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), info, true)
			}
			mode := info.ExecutionMode
			if mode == "" {
				mode = "native"
			}
			protection := info.Protection
			if protection == "" {
				protection = "unrestricted"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Started session %q (%dx%d) [protection=%s, mode=%s]\n", info.Name, info.Cols, info.Rows, protection, mode)
			return err
		},
	}

	cmd.Flags().IntVar(&cols, "cols", 120, "Terminal width in columns (1..1000)")
	cmd.Flags().IntVar(&rows, "rows", 36, "Terminal height in rows (1..500)")
	cmd.Flags().StringVar(&cmdStr, "cmd", "", "Shell command to run inside the session")
	cmd.Flags().StringVarP(&workDir, "workdir", "C", "", "Working directory for the session")
	cmd.Flags().BoolVar(&sandboxEnable, "sandbox", false, "Enable process sandboxing for the session")
	cmd.Flags().StringVar(&sandboxContainment, "containment", "", "Session containment mode (native, full); native is default, full requires --sandbox")
	cmd.Flags().StringVar(&sandboxEngine, "sandbox-engine", "", "Container engine for full containment (auto, podman, docker)")
	cmd.Flags().StringVar(&sandboxImage, "sandbox-image", "", "Linux OCI image for full containment")
	cmd.Flags().StringVar(&sandboxDriver, "sandbox-driver", "", "Native sandbox driver (auto, seatbelt, bwrap; docker/custom/none fail closed when --sandbox is enabled)")
	cmd.Flags().BoolVar(&recordEnable, "record", false, "Enable opt-in flight recording (events.jsonl + differential PNG frames)")
	cmd.Flags().StringVar(&recordDir, "record-dir", "", "Override recording output directory")
	cmd.Flags().BoolVar(&keep, "keep", false, "Keep pane open after process exits (remain-on-exit) so final screen and exit code remain inspectable")
	cmd.Flags().BoolVar(&requireWatcher, "require-watcher", false, "Require an active read-only human watcher before allowing exec, send, mouse, or job submission")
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
			sessions, err := app.New(client, cfg.Runtime.MaxOutputBytes).List(cmd.Context())
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), sessions, true)
			}

			if len(sessions) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No active taimux sessions.")
				return err
			}

			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tVIEWPORT\tSTATUS\tWATCHERS\tMODE\tPROTECTION\tCLEANUP\tCOMMAND\tCREATED")
			for _, s := range sessions {
				status := "running"
				if s.PaneDead {
					if s.ExitCode != nil {
						status = fmt.Sprintf("exited (%d)", *s.ExitCode)
					} else {
						status = "exited"
					}
				}
				mode := s.ExecutionMode
				if mode == "" {
					mode = "native"
				}
				scope := s.CleanupScope
				if scope == "" {
					scope = "process_tree"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%dx%d\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n",
					s.Name, s.Cols, s.Rows, status, s.Watchers, mode, s.Protection, scope, s.ForegroundCommand, s.CreatedAt.Format("2006-01-02T15:04:05Z"))
			}
			return tw.Flush()
		},
	}

	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newResizeCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		cols   int
		rows   int
		format string
	)

	cmd := &cobra.Command{
		Use:   "resize <name>",
		Short: "Resize a session's locked manual viewport dimensions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			if !cmd.Flags().Changed("cols") || !cmd.Flags().Changed("rows") {
				err := &app.Error{Code: "invalid_argument", Message: "viewport: both --cols and --rows are required"}
				outputApplicationError(cmd, format, err)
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
			info, err := app.NewWithConfig(client, cfg).Resize(cmd.Context(), session, cols, rows)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), info, true)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Resized session %q to %dx%d\n", info.Name, info.Cols, info.Rows)
			return err
		},
	}

	cmd.Flags().IntVar(&cols, "cols", 0, "New terminal width in columns (1..1000)")
	cmd.Flags().IntVar(&rows, "rows", 0, "New terminal height in rows (1..500)")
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
				if err := app.New(client, cfg.Runtime.MaxOutputBytes).KillAll(cmd.Context()); err != nil {
					return err
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "Killed all taimux sessions.")
				return err
			}

			name := args[0]
			if err := app.New(client, cfg.Runtime.MaxOutputBytes).Kill(cmd.Context(), name); err != nil {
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
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			command := args[1]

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

			res, execErr := app.NewWithConfig(client, cfg).Exec(cmd.Context(), tmux.ExecOptions{
				Session:       session,
				Command:       command,
				Timeout:       timeout,
				KillOnTimeout: killOnTimeout,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}

			if strings.EqualFold(format, "json") && res == nil && execErr != nil {
				outputApplicationError(cmd, format, execErr)
			}
			if strings.EqualFold(format, "json") && res != nil {
				_ = encodeCLIJSON(cmd.OutOrStdout(), res, true)
				if execErr != nil {
					return execErr
				}
				if res.ExitCode != 0 {
					return &ExitCodeError{Code: res.ExitCode}
				}
				return nil
			}

			if res != nil && res.Output != "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Output)
			}
			if res != nil && res.HasMore && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[taimux: output truncated; run 'taimux job output %s --offset %d' to read remaining output]\n", res.JobID, res.NextOffset)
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
		enterDelay time.Duration
		text       string
		jobID      string
		settle      time.Duration
		waitFor     string
		waitForNew  string
		waitForGone string
		timeout     time.Duration
		scrollback int
		styles     bool
		maxBytes   int
		screenshot string
		ruler      bool
		region     string
		scale      float64
		format     string
	)

	cmd := &cobra.Command{
		Use:   "send <name> [<keys...> | --text <str>]",
		Short: "Send keystrokes to a TUI/REPL session and optionally wait for settle or regex match",
		Long: `Send keystrokes to a TUI/REPL session and optionally wait for settle or regex match.

Use --text to transmit literal text verbatim without interpreting tmux key names.
In positional key-list mode, common tmux named keys include:
  Enter, Escape, Tab, BTab, Space, BSpace, DC (Delete)
  Up, Down, Left, Right, Home, End, PPage, NPage
  C-c, C-d, C-p, C-n, C-l (Control chords), M-x (Alt/Meta chords)`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			keys := args[1:]
			var literal *string
			if cmd.Flags().Changed("text") {
				if len(keys) > 0 {
					err := &app.Error{Code: "invalid_argument", Message: "text: supply exactly one of --text or <keys...>"}
					outputApplicationError(cmd, format, err)
					return err
				}
				literal = &text
				keys = nil
			} else if len(keys) == 0 {
				err := &app.Error{Code: "invalid_argument", Message: "text: supply exactly one of --text or <keys...>"}
				outputApplicationError(cmd, format, err)
				return err
			}

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if err := validateCLIScreenshot(cmd, client, cfg, session, screenshot, region, scale, ruler); err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			res, sendErr := app.NewWithConfig(client, cfg).Send(cmd.Context(), tmux.SendOptions{
				Session:    session,
				Keys:       keys,
				Text:       literal,
				JobID:      jobID,
				Enter:      enter,
				EnterDelay: enterDelay,
				Settle:      settle,
				WaitFor:     waitFor,
				WaitForNew:  waitForNew,
				WaitForGone: waitForGone,
				Timeout:     timeout,
				Scrollback: scrollback,
				Styles:     styles,
				MaxBytes:   maxBytes,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot, region, scale); err != nil && sendErr == nil {
					sendErr = err
				}
			}
			if res == nil {
				outputApplicationError(cmd, format, sendErr)
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && sendErr == nil {
				sendErr = err
			}
			return sendErr
		},
	}

	cmd.Flags().StringVar(&text, "text", "", "Send literal text, mutually exclusive with named keys")
	cmd.Flags().StringVar(&jobID, "job-id", "", "Explicitly associate input with the owning running job")
	cmd.Flags().BoolVar(&enter, "enter", false, "Append Enter keystroke after sending keys or --text")
	cmd.Flags().DurationVar(&enterDelay, "enter-delay", 0, "Pause between sending payload and trailing Enter key (e.g. 300ms)")
	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration (e.g. 250ms)")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().StringVar(&waitForNew, "wait-for-new", "", "Wait until a new match of this regular expression appears beyond pre-send state")
	cmd.Flags().StringVar(&waitForGone, "wait-for-gone", "", "Wait until viewport text no longer matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle, --wait-for, --wait-for-new, or --wait-for-gone")
	cmd.Flags().IntVar(&scrollback, "scrollback", 0, "Include N lines of scrollback history above the visible viewport (0..50000)")
	cmd.Flags().BoolVar(&styles, "styles", false, "Include non-default ANSI style spans (fg, bg, bold, inverse, underline)")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, max 1048576)")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&region, "region", "", "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)")
	cmd.Flags().Float64Var(&scale, "scale", 1.0, "Scale screenshot image dimensions by factor (0.25..4)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newClickCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		jobID       string
		button      string
		double      bool
		dragTo      string
		matchExpr   string
		matchIndex  int
		offsetSpec  string
		settle      time.Duration
		waitFor     string
		waitForNew  string
		waitForGone string
		timeout     time.Duration
		scrollback  int
		styles      bool
		maxBytes    int
		screenshot  string
		ruler       bool
		region      string
		scale       float64
		format      string
	)

	cmd := &cobra.Command{
		Use:   "click <name> [<col> <row>]",
		Short: "Click, double-click, or drag at 0-based (col, row) coordinates or a --match regex using SGR 1006 mouse events",
		Args:  cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			session := args[0]
			var (
				col, row             int
				offsetCol, offsetRow int
				err                  error
			)
			hasMatch := cmd.Flags().Changed("match") && matchExpr != ""
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			if hasMatch {
				if len(args) != 1 {
					err := &app.Error{Code: "invalid_argument", Message: "match: cannot combine --match with positional <col> <row> coordinates"}
					outputApplicationError(cmd, format, err)
					return err
				}
				if matchIndex < 0 {
					err := &app.Error{Code: "invalid_argument", Message: "index: must be nonnegative"}
					outputApplicationError(cmd, format, err)
					return err
				}
				if offsetSpec != "" {
					parts := strings.Split(offsetSpec, ",")
					if len(parts) != 2 {
						err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("offset: invalid coordinate %q (expected <dx>,<dy>)", offsetSpec)}
						outputApplicationError(cmd, format, err)
						return err
					}
					offsetCol, err = strconv.Atoi(strings.TrimSpace(parts[0]))
					if err != nil {
						err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("offset: invalid column offset %q", parts[0])}
						outputApplicationError(cmd, format, err)
						return err
					}
					offsetRow, err = strconv.Atoi(strings.TrimSpace(parts[1]))
					if err != nil {
						err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("offset: invalid row offset %q", parts[1])}
						outputApplicationError(cmd, format, err)
						return err
					}
				}
			} else {
				if len(args) != 3 {
					err := &app.Error{Code: "invalid_argument", Message: "click: provide either <col> <row> or --match <regex>"}
					outputApplicationError(cmd, format, err)
					return err
				}
				col, err = strconv.Atoi(args[1])
				if err != nil {
					err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("col: invalid column coordinate %q", args[1])}
					outputApplicationError(cmd, format, err)
					return err
				}
				row, err = strconv.Atoi(args[2])
				if err != nil {
					err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("row: invalid row coordinate %q", args[2])}
					outputApplicationError(cmd, format, err)
					return err
				}
			}
			if double && dragTo != "" {
				err := &app.Error{Code: "invalid_argument", Message: "click: --double and --drag-to cannot be used together"}
				outputApplicationError(cmd, format, err)
				return err
			}

			action := tmux.MouseActionClick
			var toCol, toRow int
			if double {
				action = tmux.MouseActionDoubleClick
			} else if dragTo != "" {
				parts := strings.Split(dragTo, ",")
				if len(parts) != 2 {
					err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("drag-to: invalid coordinate %q (expected <col>,<row>)", dragTo)}
					outputApplicationError(cmd, format, err)
					return err
				}
				toCol, err = strconv.Atoi(strings.TrimSpace(parts[0]))
				if err != nil {
					err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("drag-to: invalid column %q", parts[0])}
					outputApplicationError(cmd, format, err)
					return err
				}
				toRow, err = strconv.Atoi(strings.TrimSpace(parts[1]))
				if err != nil {
					err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("drag-to: invalid row %q", parts[1])}
					outputApplicationError(cmd, format, err)
					return err
				}
				action = tmux.MouseActionDrag
			}

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if err := validateCLIScreenshot(cmd, client, cfg, session, screenshot, region, scale, ruler); err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			res, mouseErr := app.NewWithConfig(client, cfg).Mouse(cmd.Context(), tmux.MouseOptions{
				JobID:      jobID,
				Session:    session,
				Action:     action,
				Button:     tmux.MouseButton(button),
				Col:         col,
				Row:         row,
				Match:       matchExpr,
				MatchIndex:  matchIndex,
				OffsetCol:   offsetCol,
				OffsetRow:   offsetRow,
				ToCol:       toCol,
				ToRow:      toRow,
				Settle:      settle,
				WaitFor:     waitFor,
				WaitForNew:  waitForNew,
				WaitForGone: waitForGone,
				Timeout:     timeout,
				Scrollback: scrollback,
				Styles:     styles,
				MaxBytes:   maxBytes,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot, region, scale); err != nil && mouseErr == nil {
					mouseErr = err
				}
			}
			if res == nil {
				outputApplicationError(cmd, format, mouseErr)
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && mouseErr == nil {
				mouseErr = err
			}
			return mouseErr
		},
	}

	cmd.Flags().StringVar(&jobID, "job-id", "", "Explicitly associate mouse input with the owning job")
	cmd.Flags().StringVar(&button, "button", "left", "Mouse button to press (left, middle, right)")
	cmd.Flags().BoolVar(&double, "double", false, "Perform a double-click at (col, row)")
	cmd.Flags().StringVar(&dragTo, "drag-to", "", "Drag to destination coordinates formatted as <col>,<row>")
	cmd.Flags().StringVar(&matchExpr, "match", "", "Click the visible viewport text matching this regular expression (mutually exclusive with <col> <row>)")
	cmd.Flags().IntVar(&matchIndex, "index", 0, "0-based occurrence index when --match matches multiple times")
	cmd.Flags().StringVar(&offsetSpec, "offset", "", "Cell offset <dx>,<dy> applied to the --match coordinate (default 0,0)")
	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration (e.g. 250ms)")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().StringVar(&waitForNew, "wait-for-new", "", "Wait until a new match of this regular expression appears beyond pre-click state")
	cmd.Flags().StringVar(&waitForGone, "wait-for-gone", "", "Wait until viewport text no longer matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle, --wait-for, --wait-for-new, or --wait-for-gone")
	cmd.Flags().IntVar(&scrollback, "scrollback", 0, "Include N lines of scrollback history above the visible viewport (0..50000)")
	cmd.Flags().BoolVar(&styles, "styles", false, "Include non-default ANSI style spans")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, max 1048576)")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&region, "region", "", "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)")
	cmd.Flags().Float64Var(&scale, "scale", 1.0, "Scale screenshot image dimensions by factor (0.25..4)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newScrollCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		jobID      string
		lines      int
		settle      time.Duration
		waitFor     string
		waitForNew  string
		waitForGone string
		timeout     time.Duration
		scrollback int
		styles     bool
		maxBytes   int
		screenshot string
		ruler      bool
		region     string
		scale      float64
		format     string
	)

	cmd := &cobra.Command{
		Use:   "scroll <name> <col> <row> <up|down>",
		Short: "Scroll the mouse wheel up or down at 0-based (col, row) ruler coordinates",
		Args:  cobra.ExactArgs(4),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			col, err := strconv.Atoi(args[1])
			if err != nil {
				err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("col: invalid column coordinate %q", args[1])}
				outputApplicationError(cmd, format, err)
				return err
			}
			row, err := strconv.Atoi(args[2])
			if err != nil {
				err := &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("row: invalid row coordinate %q", args[2])}
				outputApplicationError(cmd, format, err)
				return err
			}
			dir := tmux.ScrollDirection(strings.ToLower(strings.TrimSpace(args[3])))

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if err := validateCLIScreenshot(cmd, client, cfg, session, screenshot, region, scale, ruler); err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			res, scrollErr := app.NewWithConfig(client, cfg).Mouse(cmd.Context(), tmux.MouseOptions{
				JobID:           jobID,
				Session:         session,
				Action:          tmux.MouseActionScroll,
				Col:             col,
				Row:             row,
				ScrollDirection: dir,
				ScrollLines:     lines,
				Settle:          settle,
				WaitFor:         waitFor,
				WaitForNew:      waitForNew,
				WaitForGone:     waitForGone,
				Timeout:         timeout,
				Scrollback:      scrollback,
				Styles:          styles,
				MaxBytes:        maxBytes,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot, region, scale); err != nil && scrollErr == nil {
					scrollErr = err
				}
			}
			if res == nil {
				outputApplicationError(cmd, format, scrollErr)
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && scrollErr == nil {
				scrollErr = err
			}
			return scrollErr
		},
	}

	cmd.Flags().StringVar(&jobID, "job-id", "", "Explicitly associate mouse input with the owning job")
	cmd.Flags().IntVar(&lines, "lines", 3, "Number of scroll wheel ticks to send")
	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration (e.g. 250ms)")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().StringVar(&waitForNew, "wait-for-new", "", "Wait until a new match of this regular expression appears beyond pre-scroll state")
	cmd.Flags().StringVar(&waitForGone, "wait-for-gone", "", "Wait until viewport text no longer matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle, --wait-for, --wait-for-new, or --wait-for-gone")
	cmd.Flags().IntVar(&scrollback, "scrollback", 0, "Include N lines of scrollback history above the visible viewport (0..50000)")
	cmd.Flags().BoolVar(&styles, "styles", false, "Include non-default ANSI style spans")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, max 1048576)")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&region, "region", "", "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)")
	cmd.Flags().Float64Var(&scale, "scale", 1.0, "Scale screenshot image dimensions by factor (0.25..4)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newWaitCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		waitDur    time.Duration
		settle      time.Duration
		waitFor     string
		waitForNew  string
		waitForGone string
		timeout     time.Duration
		scrollback int
		styles     bool
		maxBytes   int
		screenshot string
		ruler      bool
		region     string
		scale      float64
		format     string
	)

	cmd := &cobra.Command{
		Use:   "wait <name>",
		Short: "Pause or wait for terminal settle / regex conditions on a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if err := validateCLIScreenshot(cmd, client, cfg, session, screenshot, region, scale, ruler); err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			res, waitErr := app.NewWithConfig(client, cfg).Wait(cmd.Context(), tmux.WaitOptions{
				Session:    session,
				For:        waitDur,
				Settle:      settle,
				WaitFor:     waitFor,
				WaitForNew:  waitForNew,
				WaitForGone: waitForGone,
				Timeout:     timeout,
				Scrollback: scrollback,
				Styles:     styles,
				MaxBytes:   maxBytes,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot, region, scale); err != nil && waitErr == nil {
					waitErr = err
				}
			}
			if res == nil {
				outputApplicationError(cmd, format, waitErr)
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && waitErr == nil {
				waitErr = err
			}
			return waitErr
		},
	}

	cmd.Flags().DurationVar(&waitDur, "for", 0, "Fixed duration to pause before checking conditions (e.g. 2s)")
	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().StringVar(&waitForNew, "wait-for-new", "", "Wait until a new match of this regular expression appears")
	cmd.Flags().StringVar(&waitForGone, "wait-for-gone", "", "Wait until viewport text no longer matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle, --wait-for, --wait-for-new, or --wait-for-gone")
	cmd.Flags().IntVar(&scrollback, "scrollback", 0, "Include N lines of scrollback history above the visible viewport (0..50000)")
	cmd.Flags().BoolVar(&styles, "styles", false, "Include non-default ANSI style spans")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, max 1048576)")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&region, "region", "", "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)")
	cmd.Flags().Float64Var(&scale, "scale", 1.0, "Scale screenshot image dimensions by factor (0.25..4)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newCaptureCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		settle      time.Duration
		waitFor     string
		waitForNew  string
		waitForGone string
		timeout     time.Duration
		scrollback int
		styles     bool
		maxBytes   int
		cursor     string
		screenshot  string
		ruler       bool
		region      string
		trim        bool
		scale       float64
		format      string
	)

	cmd := &cobra.Command{
		Use:   "capture <name>",
		Short: "Capture visible viewport text, cursor coordinates, metadata, and optional PNG screenshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]

			var overrides config.Overrides
			if cmd.Flags().Changed("ruler") {
				overrides.Ruler = &ruler
			}
			cfg, _, err := loadConfig(rootOpts, overrides)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if cursor != "" {
				hasShot := screenshot != "" || cmd.Flags().Changed("scale") || cmd.Flags().Changed("ruler")
				if err := app.ValidateContinuation(cursor, scrollback, waitFor, waitForNew, waitForGone, settle, styles, trim, region, hasShot); err != nil {
					outputApplicationError(cmd, format, err)
					return err
				}
			}

			if err := validateCLIScreenshot(cmd, client, cfg, session, screenshot, region, scale, ruler); err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			res, capErr := app.NewWithConfig(client, cfg).Capture(cmd.Context(), tmux.CaptureOptions{
				Session:     session,
				IncludeANSI: screenshot != "" || styles,
				Settle:      settle,
				WaitFor:     waitFor,
				WaitForNew:  waitForNew,
				WaitForGone: waitForGone,
				Timeout:     timeout,
				Scrollback:  scrollback,
				Styles:      styles,
				MaxBytes:    maxBytes,
				Cursor:      cursor,
				Region:      region,
				Trim:        trim,
			})
			if res != nil && res.RecordingError != "" && !strings.EqualFold(format, "json") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "recording warning: %s\n", res.RecordingError)
			}
			if res != nil && screenshot != "" {
				if err := maybeRenderScreenshot(cfg, res, screenshot, region, scale); err != nil && capErr == nil {
					capErr = err
				}
			}
			if res == nil {
				outputApplicationError(cmd, format, capErr)
			}
			if err := outputCaptureResult(cmd, res, format); err != nil && capErr == nil {
				capErr = err
			}
			return capErr
		},
	}

	cmd.Flags().DurationVar(&settle, "settle", 0, "Wait until the screen remains unchanged for this duration")
	cmd.Flags().StringVar(&waitFor, "wait-for", "", "Wait until viewport text matches this regular expression")
	cmd.Flags().StringVar(&waitForNew, "wait-for-new", "", "Wait until a new match of this regular expression appears")
	cmd.Flags().StringVar(&waitForGone, "wait-for-gone", "", "Wait until viewport text no longer matches this regular expression")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "Maximum time to wait for --settle, --wait-for, --wait-for-new, or --wait-for-gone")
	cmd.Flags().IntVar(&scrollback, "scrollback", 0, "Include N lines of scrollback history above the visible viewport (0..50000)")
	cmd.Flags().BoolVar(&styles, "styles", false, "Include non-default ANSI style spans (fg, bg, bold, inverse, underline)")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, max 1048576)")
	cmd.Flags().StringVar(&screenshot, "screenshot", "", "Save a PNG screenshot to the given file path (or \"auto\")")
	cmd.Flags().BoolVar(&ruler, "ruler", false, "Draw row/column coordinate ruler on the screenshot")
	cmd.Flags().StringVar(&region, "region", "", "Crop captured text (and optional screenshot) to 0-based cell region col,row,w,h (e.g. 0,0,80,36)")
	cmd.Flags().BoolVar(&trim, "trim", false, "Drop blank lines and box-drawing/border-only lines from captured text")
	cmd.Flags().Float64Var(&scale, "scale", 1.0, "Scale screenshot image dimensions by factor (0.25..4)")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Opaque continuation cursor from a truncated capture response")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

var screenshotHook func(cfg config.Config, res *tmux.CaptureResult, targetPath string) (string, error)

func maybeRenderScreenshot(cfg config.Config, res *tmux.CaptureResult, screenshotArg string, regionSpec string, scale float64) error {
	if err := app.ValidateScreenshot(regionSpec, scale, cfg.Screenshot.FontSize, res.Cols, res.Rows, cfg.Screenshot.Ruler); err != nil {
		return err
	}
	if screenshotHook != nil {
		outPath, err := screenshotHook(cfg, res, screenshotArg)
		if err != nil {
			return err
		}
		res.ScreenshotPath = outPath
		return nil
	}
	reg, err := render.ParseCropRegion(regionSpec)
	if err != nil {
		return err
	}
	ansiText := res.ANSI
	if ansiText == "" {
		ansiText = res.Text
	}
	rasterOpts := render.RasterOptions{
		Session:       res.Session,
		ANSI:          ansiText,
		Cols:          res.Cols,
		Rows:          res.Rows,
		CursorX:       res.CursorX,
		CursorY:       res.CursorY,
		CursorVisible: res.CursorVisible,
		ShowCursor:    cfg.Screenshot.ShowCursor,
		Ruler:         cfg.Screenshot.Ruler,
		Region:        reg,
		Scale:         scale,
		Font:          cfg.Screenshot.Font,
		FontSize:      cfg.Screenshot.FontSize,
		Theme:         cfg.Screenshot.Theme,
		OutputDir:     cfg.Screenshot.OutputDir,
	}
	img := render.Rasterize(rasterOpts)
	res.ScreenshotWidth = img.Bounds().Dx()
	res.ScreenshotHeight = img.Bounds().Dy()
	outPath, _, err := render.SaveScreenshot(rasterOpts, screenshotArg)
	if err != nil {
		return err
	}
	res.ScreenshotPath = outPath
	return nil
}

func validateCLIScreenshot(cmd *cobra.Command, client *tmux.Client, cfg config.Config, session, screenshot, region string, scale float64, ruler bool) error {
	if screenshot == "" && !cmd.Flags().Changed("scale") {
		if cmd.Flags().Changed("region") {
			if _, err := render.ParseCropRegion(region); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "region: " + err.Error()}
			}
		}
		return nil
	}
	if cmd.Flags().Changed("scale") && scale == 0 {
		return &app.Error{Code: "invalid_argument", Message: "scale: must be between 0.25 and 4"}
	}
	info, err := app.New(client).Session(cmd.Context(), session)
	if err != nil {
		return err
	}
	return app.ValidateScreenshot(region, scale, cfg.Screenshot.FontSize, info.Cols, info.Rows, cfg.Screenshot.Ruler || ruler)
}

func validateOutputFormat(format string) error {
	if strings.EqualFold(format, "text") || strings.EqualFold(format, "json") {
		return nil
	}
	return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("format: unsupported format %q (expected \"text\" or \"json\")", format)}
}

func encodeCLIJSON(out io.Writer, v any, indent bool) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

func outputApplicationError(cmd *cobra.Command, format string, err error) {
	if !strings.EqualFold(format, "json") || err == nil {
		return
	}
	var appErr *app.Error
	if errors.As(err, &appErr) {
		_ = encodeCLIJSON(cmd.OutOrStdout(), appErr, false)
		return
	}
	_ = encodeCLIJSON(cmd.OutOrStdout(), &app.Error{Code: "error", Message: err.Error()}, false)
}

func outputCaptureResult(cmd *cobra.Command, res *tmux.CaptureResult, format string) error {
	if res == nil {
		return nil
	}
	if strings.EqualFold(format, "json") {
		return encodeCLIJSON(cmd.OutOrStdout(), res, true)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), res.Text); err != nil {
		return err
	}
	if len(res.Styles) > 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "[styles]")
		for _, s := range res.Styles {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  row=%d col=%d..%d fg=%s bg=%s bold=%v inv=%v ul=%v %q\n",
				s.Row, s.StartCol, s.EndCol, s.FG, s.BG, s.Bold, s.Inverse, s.Underline, s.Text)
		}
	}
	if res.ScreenshotPath != "" {
		if res.ScreenshotWidth > 0 && res.ScreenshotHeight > 0 {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[screenshot: %s (%dx%d)]\n", res.ScreenshotPath, res.ScreenshotWidth, res.ScreenshotHeight)
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[screenshot: %s]\n", res.ScreenshotPath)
		}
	}
	if res.Truncated || res.HasMore {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[taimux: truncated snapshot=%s has_more=%v", res.SnapshotID, res.HasMore)
		if res.NextCursor != "" {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), " next_cursor=%s", res.NextCursor)
		}
		if res.OmittedRows > 0 || res.OmittedBytes > 0 {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), " omitted_rows=%d omitted_bytes=%d", res.OmittedRows, res.OmittedBytes)
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "]")
	}
	if res.PaneDead {
		if res.ExitCode != nil {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[session %q ended (exit %d)]\n", res.Session, *res.ExitCode)
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[session %q ended]\n", res.Session)
		}
	}
	return nil
}

// DoctorReport holds diagnostic results for `taimux doctor`.
type DoctorReport struct {
	TmuxBinary                  string             `json:"tmux_binary"`
	TmuxVersion                 string             `json:"tmux_version"`
	Socket                      string             `json:"socket"`
	ContainmentMode             string             `json:"containment_mode"`
	SandboxDriver               string             `json:"sandbox_driver"`
	SandboxAvailable            bool               `json:"sandbox_available"`
	NativeCleanupScope          string             `json:"native_cleanup_scope"`
	FullContainmentEngine       string             `json:"full_containment_engine"`
	FullContainmentSupported    bool               `json:"full_containment_supported"`
	FullContainmentReason       string             `json:"full_containment_reason,omitempty"`
	FullContainmentCleanupScope string             `json:"full_containment_cleanup_scope"`
	DiscoveredFonts             []string           `json:"discovered_fonts"`
	EmbeddedFallback            bool               `json:"embedded_fallback"`
	SandboxSupported            bool                  `json:"sandbox_supported"`
	SandboxReason               string                `json:"sandbox_reason,omitempty"`
	Sessions                    []tmux.SessionInfo      `json:"sessions"`
	ReconcileIssues             []tmux.ReconcileIssue   `json:"reconcile_issues,omitempty"`
	ConfigProvenance            config.ConfigProvenance `json:"config_provenance"`
	EffectiveSandbox            config.SandboxConfig    `json:"effective_sandbox"`
	EffectiveMCP                config.MCPConfig        `json:"effective_mcp"`
}

func newDoctorCmd(rootOpts *rootOptions) *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Verify tmux installation, font resolution chain, and sandbox availability",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			cfg, _, err := loadConfig(rootOpts, config.Overrides{})
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			bin, ver, err := tmux.ResolveBinary(cfg.Tmux.Binary)
			if err != nil {
				err = fmt.Errorf("tmux check failed: %w", err)
				outputApplicationError(cmd, format, err)
				return err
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

			policy := sandbox.PolicyFromConfig(cfg.Sandbox, "")
			nativePolicy := policy
			nativePolicy.Containment = sandbox.ContainmentNative
			_, supportErr := sandbox.ServerSupport(nativePolicy)
			fullEngine, fullErr := sandbox.FullContainmentSupport(policy)
			client, err := tmux.NewClient(bin, cfg.Tmux.Socket)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			sessions, err := app.New(client, cfg.Runtime.MaxOutputBytes).List(cmd.Context())
			if err != nil {
				err = fmt.Errorf("inspect namespace registry: %w", err)
				outputApplicationError(cmd, format, err)
				return err
			}
			reconcileIssues, err := client.Reconcile(cmd.Context(), false)
			if err != nil {
				err = fmt.Errorf("reconcile namespace: %w", err)
				outputApplicationError(cmd, format, err)
				return err
			}
			fonts := render.DiscoverLocalNerdFonts()
			nativeScope := sandbox.NativeCleanupScope(resolvedDrvName, true)
			if !cfg.Sandbox.Enabled {
				nativeScope = sandbox.NativeCleanupScope(resolvedDrvName, false)
			}
			report := DoctorReport{
				TmuxBinary:                  bin,
				TmuxVersion:                 ver,
				Socket:                      cfg.Tmux.Socket,
				ContainmentMode:             policy.EffectiveContainment(),
				SandboxDriver:               resolvedDrvName,
				SandboxAvailable:            drvAvail,
				NativeCleanupScope:          nativeScope,
				FullContainmentEngine:       fullEngine,
				FullContainmentSupported:    fullErr == nil,
				FullContainmentCleanupScope: tmux.CleanupScopeContainer,
				DiscoveredFonts:             fonts,
				EmbeddedFallback:            true,
				SandboxSupported:            supportErr == nil,
				Sessions:                    sessions,
				ReconcileIssues:             reconcileIssues,
				ConfigProvenance:            cfg.Provenance,
				EffectiveSandbox:            cfg.Sandbox,
				EffectiveMCP:                cfg.MCP,
			}

			if supportErr != nil {
				report.SandboxReason = supportErr.Error()
			}
			if fullErr != nil {
				report.FullContainmentReason = fullErr.Error()
			}
			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), report, true)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "tmux binary:       %s (%s)\n", report.TmuxBinary, report.TmuxVersion)
			_, _ = fmt.Fprintf(out, "tmux socket:       %s\n", report.Socket)
			_, _ = fmt.Fprintf(out, "containment mode:  %s\n", report.ContainmentMode)
			_, _ = fmt.Fprintf(out, "sandbox driver:    %s (available: %v, cleanup_scope: %s)\n", report.SandboxDriver, report.SandboxAvailable, report.NativeCleanupScope)
			if report.SandboxReason != "" {
				_, _ = fmt.Fprintf(out, "protected server:  supported: %v (%s)\n", report.SandboxSupported, report.SandboxReason)
			} else {
				_, _ = fmt.Fprintf(out, "protected server:  supported: %v\n", report.SandboxSupported)
			}
			if report.FullContainmentReason != "" {
				_, _ = fmt.Fprintf(out, "full containment:  engine: %s, supported: %v, cleanup_scope: %s (%s)\n", report.FullContainmentEngine, report.FullContainmentSupported, report.FullContainmentCleanupScope, report.FullContainmentReason)
			} else {
				_, _ = fmt.Fprintf(out, "full containment:  engine: %s, supported: %v, cleanup_scope: %s\n", report.FullContainmentEngine, report.FullContainmentSupported, report.FullContainmentCleanupScope)
			}
			globalState := "not found"
			if report.ConfigProvenance.GlobalLoaded {
				globalState = "loaded"
			}
			_, _ = fmt.Fprintf(out, "global config:     %s (%s)\n", report.ConfigProvenance.GlobalPath, globalState)
			if report.ConfigProvenance.ProjectPath != "" {
				projState := "trusted"
				if report.ConfigProvenance.ProjectIgnored {
					projState = "ignored (untrusted)"
				}
				_, _ = fmt.Fprintf(out, "project config:    %s (%s)\n", report.ConfigProvenance.ProjectPath, projState)
			} else {
				_, _ = fmt.Fprintf(out, "project config:    none\n")
			}
			_, _ = fmt.Fprintf(out, "effective sandbox: enabled=%v containment=%s allow_network=%v driver=%s\n",
				report.EffectiveSandbox.Enabled, report.EffectiveSandbox.Containment, report.EffectiveSandbox.AllowNetwork, report.EffectiveSandbox.Driver)
			_, _ = fmt.Fprintf(out, "mcp policy:        allow_image_override=%v allow_kill_all=%v require_watcher=%v\n",
				report.EffectiveMCP.AllowImageOverride, report.EffectiveMCP.AllowKillAll, report.EffectiveMCP.RequireWatcher)
			for _, session := range report.Sessions {
				if session.Protection == "legacy_unverified" {
					_, _ = fmt.Fprintf(out, "legacy session: %s (protection unverified; restart to obtain current policy)\n", session.Name)
				}
			}
			for _, issue := range report.ReconcileIssues {
				_, _ = fmt.Fprintf(out, "reconcile [%s] %s: %s (recovery: %s)\n", issue.State, issue.Session, issue.Detail, issue.Recovery)
			}
			_, _ = fmt.Fprintf(out, "local nerd fonts:  %d discovered\n", len(report.DiscoveredFonts))
			_, _ = fmt.Fprintf(out, "font chain:        procedural primitives -> local nerd fonts (%d) -> embedded symbols -> OS monospace\n", len(report.DiscoveredFonts))
			_, _ = fmt.Fprintf(out, "embedded fallback: enabled (procedural primitives + embedded symbol fallback)\n")
			return nil
		},
	}

	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newRecordDaemonCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		session    string
		sessionID  string
		recDir     string
		intervalMs int
	)

	cmd := &cobra.Command{
		Use:    "__record-daemon",
		Short:  "Internal differential screen sampler for active recorded sessions",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rec, err := recorder.OpenSession(recDir)
			if err != nil {
				return err
			}
			socket := rootOpts.socket
			if socket == "" && rec.Meta.Namespace != "" && rec.Meta.Namespace != "default" {
				socket = rec.Meta.Namespace
			}
			client, err := tmux.NewClient(rootOpts.tmuxBin, socket)
			if err != nil {
				return err
			}
			if sessionID == "" {
				sessionID = rec.Meta.SessionID
			}
			if intervalMs <= 0 {
				intervalMs = rec.Meta.IntervalMs
			}
			shotCfg := config.Default().Screenshot
			if rec.Meta.Screenshot != nil {
				shotCfg = *rec.Meta.Screenshot
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, syscall.SIGINT)
			defer stop()
			return recorder.RunSampler(ctx, recorder.SamplerOptions{
				Client:     client,
				Recorder:   rec,
				Session:    session,
				SessionID:  sessionID,
				Interval:   time.Duration(intervalMs) * time.Millisecond,
				Screenshot: shotCfg,
			})
		},
	}

	cmd.Flags().StringVar(&session, "session", "", "Session name")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "Immutable session identity")
	cmd.Flags().StringVar(&recDir, "dir", "", "Recording session directory")
	cmd.Flags().IntVar(&intervalMs, "interval-ms", 100, "Sampling interval in milliseconds")
	return cmd
}

func resolveRecordingSessionDir(ctx context.Context, rootOpts *rootOptions, recordDirFlag, runIDFlag, session string) (*recorder.Recorder, error) {
	var overrides config.Overrides
	if recordDirFlag != "" {
		overrides.RecordingDir = &recordDirFlag
	}
	cfg, wd, err := loadConfig(rootOpts, overrides)
	if err != nil {
		return nil, err
	}

	recRoot := recorder.ResolveOutputDir(cfg.Recording.OutputDir, wd)
	if strings.TrimSpace(runIDFlag) != "" {
		runID := strings.TrimSpace(runIDFlag)
		rec, err := recorder.FindRun(recRoot, runID)
		if err != nil && recordDirFlag == "" {
			if indexed, idxErr := recorder.LookupUserRunByID(runID); idxErr == nil {
				rec, err = indexed, nil
			}
		}
		if err != nil {
			if recorder.IsNotFoundError(err) {
				return nil, fmt.Errorf("no recording found for run %q (was the session started with --record? Use --record-dir to specify a custom path)", runID)
			}
			return nil, fmt.Errorf("no recording found for run %q: %w", runID, err)
		}
		if session != "" && rec.Meta.Session != session {
			return nil, fmt.Errorf("recording run %q belongs to session %q, not %q", runID, rec.Meta.Session, session)
		}
		return rec, nil
	}

	var recDir string
	if recordDirFlag == "" {
		if client, err := tmux.NewClient(cfg.Tmux.Binary, cfg.Tmux.Socket); err == nil {
			if info, err := client.Session(ctx, session); err == nil && info != nil {
				recDir, _ = app.ActiveRecordingDir(cfg.Tmux.Socket, info.ID)
			}
		}
	}
	var rec *recorder.Recorder
	if recDir != "" {
		rec, err = recorder.OpenSession(recDir)
	} else {
		recDir = recRoot
		rec, err = recorder.FindSessionInNamespace(recDir, cfg.Tmux.Socket, session)
		if err != nil && recordDirFlag == "" {
			if indexed, idxErr := recorder.LookupUserRunBySession(cfg.Tmux.Socket, session); idxErr == nil {
				rec, err = indexed, nil
			}
		}
	}
	if err != nil {
		if recorder.IsNotFoundError(err) {
			return nil, fmt.Errorf("no recording found for session %q (was it started with --record? Use --record-dir to specify a custom path)", session)
		}
		return nil, fmt.Errorf("no recording found for session %q: %w", session, err)
	}
	return rec, nil
}

func newLogCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		recordDir string
		runID     string
		format    string
	)

	cmd := &cobra.Command{
		Use:   "log <name>",
		Short: "Inspect the chronological flight recorder timeline of a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			rec, err := resolveRecordingSessionDir(cmd.Context(), rootOpts, recordDir, runID, session)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			events, err := rec.ReadEvents()
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), events, true)
			}

			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "SEQ\tELAPSED\tTYPE\tEXIT\tSUMMARY\tFRAME")
			for _, ev := range events {
				exitStr := "-"
				if ev.ExitCode != nil {
					exitStr = strconv.Itoa(*ev.ExitCode)
				}
				_, _ = fmt.Fprintf(tw, "%d\t+%dms\t%s\t%s\t%s\t%s\n",
					ev.Seq, ev.ElapsedMs, ev.Type, exitStr, ev.Summary, ev.Frame)
			}
			return tw.Flush()
		},
	}

	cmd.Flags().StringVar(&recordDir, "record-dir", "", "Override recording output directory")
	cmd.Flags().StringVar(&runID, "run", "", "Select a specific historical recording run ID")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newReplayCmd(rootOpts *rootOptions) *cobra.Command {
	var (
		htmlPath  string
		recordDir string
		runID     string
		format    string
	)

	cmd := &cobra.Command{
		Use:   "replay <name>",
		Short: "Export a self-contained, time-accurate HTML flight player for a recorded session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			session := args[0]
			rec, err := resolveRecordingSessionDir(cmd.Context(), rootOpts, recordDir, runID, session)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}
			outFile, err := recorder.GenerateHTMLReplay(rec, htmlPath)
			if err != nil {
				outputApplicationError(cmd, format, err)
				return err
			}

			if strings.EqualFold(format, "json") {
				payload := map[string]any{
					"session":   session,
					"html_path": outFile,
				}
				if rec.Meta.RunID != "" {
					payload["run_id"] = rec.Meta.RunID
				}
				return encodeCLIJSON(cmd.OutOrStdout(), payload, true)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Generated HTML flight replay: %s\n", outFile)
			return err
		},
	}

	cmd.Flags().StringVar(&htmlPath, "html", "", "Output file path for the standalone HTML replay player (default: unique temporary file)")
	cmd.Flags().StringVar(&recordDir, "record-dir", "", "Override recording output directory")
	cmd.Flags().StringVar(&runID, "run", "", "Select a specific historical recording run ID")
	cmd.Flags().StringVar(&format, "format", "text", "Output format (text, json)")
	return cmd
}

func newVersionCmd() *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print taimux version, commit, build date, and runtime platform metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateOutputFormat(format); err != nil {
				return err
			}
			info := version.Info()
			if strings.EqualFold(format, "json") {
				return encodeCLIJSON(cmd.OutOrStdout(), info, true)
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), version.String())
			return err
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

func newWatchKillCmd(opts *rootOptions) *cobra.Command {
	var name, identity, server string
	cmd := &cobra.Command{Use: "__watch-kill", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if name == "" || identity == "" {
			return fmt.Errorf("missing emergency target identity")
		}
		// Emergency termination must not depend on a project YAML file remaining
		// readable/valid after the watcher attached.
		c, err := tmux.NewClient(opts.tmuxBin, opts.socket)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
		defer cancel()
		return app.New(c).EmergencyKill(ctx, name, identity, server)
	}}
	cmd.Flags().StringVar(&name, "session", "", "Exact registered session name")
	cmd.Flags().StringVar(&identity, "identity", "", "Immutable session identity")
	cmd.Flags().StringVar(&server, "server", "", "Expected server process identity")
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

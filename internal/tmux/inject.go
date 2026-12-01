package tmux

import (
	"context"
	"fmt"
	"strings"
)

// Inject transmits a complete input action without observing the resulting
// viewport. Controllers use this to distinguish dispatch from shell exit and
// to release mutation ownership before a potentially long capture wait.
func (c *Client) Inject(ctx context.Context, opts SendOptions) error {
	if !c.bound {
		bound, err := c.Bind(ctx, opts.Session)
		if err != nil {
			return err
		}
		return bound.Inject(ctx, opts)
	}
	if opts.Text != nil && len(opts.Keys) > 0 {
		return fmt.Errorf("text and keys are mutually exclusive")
	}
	if opts.Text != nil && strings.ContainsRune(*opts.Text, 0) {
		return fmt.Errorf("text cannot contain NUL")
	}
	for _, key := range opts.Keys {
		if strings.ContainsRune(key, 0) {
			return fmt.Errorf("keys cannot contain NUL")
		}
	}
	if opts.Text != nil {
		if stderr, err := c.sendKeys(ctx, opts.Session, "-l", "--", *opts.Text); err != nil {
			return fmt.Errorf("tmux literal input: %w (%s)", err, stderr)
		}
	} else if len(opts.Keys) > 0 {
		if stderr, err := c.sendKeys(ctx, opts.Session, append([]string{"--"}, opts.Keys...)...); err != nil {
			return fmt.Errorf("tmux key input: %w (%s)", err, stderr)
		}
	}
	if opts.Enter {
		if stderr, err := c.sendKeys(ctx, opts.Session, "Enter"); err != nil {
			return fmt.Errorf("tmux Enter input: %w (%s)", err, stderr)
		}
	}
	return nil
}

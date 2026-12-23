package cli

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Microck/vinted-cli/internal/config"
	"github.com/Microck/vinted-cli/internal/galleton"
	"github.com/Microck/vinted-cli/internal/throttle"
	"github.com/Microck/vinted-cli/internal/vinted"
)

func (a *App) authServiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage optional unattended session renewal",
		Long: `Galleton, the session engine, renews the stored session while vinted commands,
watches or the MCP server run, and stops ten minutes after the last call.
"enable" keeps it running from OS login on (a systemd user unit, a LaunchAgent,
or a Windows scheduled task), so the session renews even when nothing else runs.

There is one engine and one service per user, shared by every CLI that uses
Galleton. "disable" therefore ends background renewal for all of them. No login
is deleted, and commands still renew their session when they run.`,
	}
	cmd.AddCommand(
		&cobra.Command{Use: "enable", Short: "Enable unattended renewal at OS login", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.enableRenewal(cmd.Context()); err != nil {
				return err
			}
			return a.printService(cmd.Context())
		}},
		&cobra.Command{Use: "disable", Short: "Remove unattended renewal, for every CLI that shares it", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if a.hasPrivateEngine() {
				if err := retireOldService(ctx, a.privateEngineDir(), nil); err != nil {
					return err
				}
			}
			if dir, err := galleton.Dir(); err != nil {
				return err
			} else if galleton.ServiceInstalled(ctx, dir) {
				if err := galleton.RemoveService(ctx, dir); err != nil {
					return err
				}
				fmt.Fprintln(a.Stderr, "vinted: background renewal is off for every CLI that uses Galleton, not only this one")
			}
			return a.printService(ctx)
		}},
		&cobra.Command{Use: "status", Short: "Inspect the session engine without starting it", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			return a.printService(cmd.Context())
		}},
	)
	return cmd
}

func (a *App) printService(ctx context.Context) error {
	dir, err := galleton.Dir()
	if err != nil {
		return err
	}
	return a.Printer.Print(map[string]any{
		"running":           galleton.Running(ctx, dir),
		"startup_installed": galleton.ServiceInstalled(ctx, dir),
		"state_dir":         dir,
	})
}

// recordEngineBlocks starts the shared cooldown for a site whose scheduled
// renewal the bot protection blocked. Nothing else reports it: the engine
// pauses its own calls to the site, but the CLI's gate does not know, and no
// command saw the block. reported holds
// the retry time already handled per session, so one block counts once.
func (a *App) recordEngineBlocks(ctx context.Context, c *galleton.Client, reported map[string]time.Time) error {
	sessions, err := c.List(ctx)
	if err != nil {
		return err
	}
	active, err := a.Gate.Cooldowns()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		// A retry time already past is a back-off the engine is about to end
		// with a new attempt, not a fresh block.
		if s.Status != "retry_wait" || s.Error == nil || s.Error.Code != "upstream_blocked" || !time.Now().Before(s.NextRefresh) || reported[s.ID].Equal(s.NextRefresh) {
			continue
		}
		base := vinted.ProviderBase(s.Provider, a.Client.Base)
		if base == "" {
			continue // Another CLI's session: the engine is shared.
		}
		u, err := url.Parse(base)
		if err != nil {
			continue
		}
		if until, ok := active[u.Host]; ok && !until.Before(s.NextRefresh) {
			// A running cooldown already covers the engine's retry; make
			// sure the provider holds for it (a pause only ever extends).
			if err := c.Pause(ctx, s.Provider, time.Until(until)); err != nil {
				return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", u.Host, managedError(err))
			}
			reported[s.ID] = s.NextRefresh
			continue
		}
		g := throttle.New(a.Paths.StateDir, base, throttle.Options{Clock: throttleClock})
		wait, err := g.Block("vinted's bot protection (Datadome/Cloudflare) blocked the session engine's scheduled token renewal", time.Until(s.NextRefresh))
		if err != nil {
			return err
		}
		if err := c.Pause(ctx, s.Provider, wait); err != nil {
			return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", u.Host, managedError(err))
		}
		// Only now handled: a failure above is retried on the next check.
		reported[s.ID] = s.NextRefresh
	}
	return nil
}

// oldService is the login service vinted-cli 0.5 and older installed for its own
// engine in dir: the file that shows it exists, and the commands that stop it
// and make the system forget it. It goes away together with
// galleton.AdoptPrivate.
func oldService(dir string) (file string, stop, forget []string) {
	sum := sha256.Sum256([]byte(dir))
	name := fmt.Sprintf("vinted-session-%x", sum[:8])
	switch runtime.GOOS {
	case "linux":
		file = filepath.Join(config.UserHome(), ".config", "systemd", "user", name+".service")
		stop = []string{"systemctl", "--user", "disable", "--now", name + ".service"}
	case "darwin":
		file = filepath.Join(config.UserHome(), "Library", "LaunchAgents", "dev.micr."+name+".plist")
		stop = []string{"launchctl", "unload", file}
	case "windows":
		file = filepath.Join(dir, "startup-installed")
		// Deleting a task does not end the process it started.
		stop = []string{"schtasks", "/End", "/TN", name}
		forget = []string{"schtasks", "/Delete", "/TN", name, "/F"}
	}
	return file, stop, forget
}

// retireOldService stops and removes the old service. replace, if not nil, puts
// the shared engine's in its place: the user asked for renewal between commands.
// The old one's file goes last, so after a failure the next call finds it and
// repeats the rest.
func retireOldService(ctx context.Context, dir string, replace func() error) error {
	file, stop, forget := oldService(dir)
	if _, err := os.Stat(file); err != nil {
		return nil
	}
	err := exec.CommandContext(ctx, stop[0], stop[1:]...).Run()
	switch {
	case forget != nil:
		err = nil // Ending a task that does not run fails. forget decides.
	case err != nil && runtime.GOOS == "darwin":
		// Unloading fails too if an earlier attempt already did it. Only an
		// agent that launchd still knows would start the old engine again.
		if exec.CommandContext(ctx, "launchctl", "list", strings.TrimSuffix(filepath.Base(file), ".plist")).Run() != nil {
			err = nil
		}
	}
	if err == nil && replace != nil {
		err = replace()
	}
	if err == nil && forget != nil {
		err = exec.CommandContext(ctx, forget[0], forget[1:]...).Run()
	}
	if err != nil {
		return fmt.Errorf("replacing or removing the previous renewal service: %w", err)
	}
	return os.Remove(file)
}

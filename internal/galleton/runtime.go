package galleton

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	sdk "github.com/Microck/galleton/client"

	"github.com/Microck/vinted-cli/internal/filelock"
)

// pinned is galleton.json of the Galleton release this CLI needs: the version
// and the checksum of its program for every system.
//
//go:embed galleton.json
var pinned []byte

// dirEnv selects another state directory, for a daemon the user runs apart
// from the shared one.
const dirEnv = "VINTED_GALLETON_DIR"

// OwnDir reports whether the user chose a state directory with dirEnv.
func OwnDir() bool { return os.Getenv(dirEnv) != "" }

// Dir is the daemon's state directory: the one all programs of the user share,
// unless dirEnv names another.
func Dir() (string, error) {
	if dir := os.Getenv(dirEnv); dir != "" {
		return filepath.Abs(dir)
	}
	return sdk.DefaultDir()
}

func program(dir string) string {
	name := "galleton"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, "bin", name)
}

// Installed reports whether any program of the user set Galleton up. Without
// it there is no saved session, and nothing to pause, remove or renew.
func Installed(dir string) bool {
	_, err := os.Stat(program(dir))
	return err == nil
}

// Open connects to the shared daemon in dir and registers providers. It
// downloads Galleton if the user has none, or only an older one, and starts it
// if it is not running. replace lets a provider that saved sessions use change
// its proxy.
func Open(ctx context.Context, dir string, providers []json.RawMessage, replace bool) (*Client, error) {
	var release sdk.Release
	if err := json.Unmarshal(pinned, &release); err != nil {
		return nil, err
	}
	client, err := sdk.Open(ctx, sdk.Options{Release: release, Providers: providers, Replace: replace, Dir: dir})
	if err != nil {
		var apiErr *sdk.Error
		if ctx.Err() != nil || errors.As(err, &apiErr) {
			return nil, safeError(ctx, err)
		}
		return nil, fmt.Errorf("the session engine could not be started: %w", err)
	}
	return &Client{sdk: client}, nil
}

// run executes one command of the installed Galleton. None of the commands
// used here start the shared daemon or take a secret.
func run(ctx context.Context, dir, command string, args ...string) ([]byte, error) {
	words := append(strings.Fields(command), "--dir", dir)
	cmd := exec.CommandContext(ctx, program(dir), append(words, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("galleton %s: %w: %s", command, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// Hold pauses a provider for d, whether the daemon runs or not. A pause is
// saved and outlives restarts, so whichever program starts the daemon next, it
// sends nothing to the site. That is why a stopped daemon is not simply
// started and then paused: it renews a due session the moment it starts.
// Instead `serve --pause` saves the pause before anything can be sent, and
// ends by itself right after.
func Hold(ctx context.Context, dir, provider string, d time.Duration) error {
	// The first start writes adapters.json. Before that there is no session.
	if _, err := os.Stat(filepath.Join(dir, "adapters.json")); err != nil || !Installed(dir) {
		return nil
	}
	seconds := pauseSeconds(d)
	var err error
	// Another program may start or stop the daemon between the two commands.
	for range 3 {
		if _, err = run(ctx, dir, "pause", "--seconds", fmt.Sprint(seconds), provider); err == nil || unregistered(err) {
			return nil
		}
		if _, err = run(ctx, dir, "serve", "--listen", "127.0.0.1:0", "--managed", "--idle-timeout", "100ms", "--pause", fmt.Sprintf("%s=%d", provider, seconds)); err == nil || unregistered(err) {
			return nil
		}
	}
	return err
}

// unregistered is a pause for a site nobody logged in to: nothing renews there.
func unregistered(err error) bool { return strings.Contains(err.Error(), "Provider not found") }

// Unpause lifts a saved pause. It starts the daemon if needed: the pause has to
// go from its vault too.
func Unpause(ctx context.Context, dir, provider string) error {
	if !Installed(dir) {
		return nil
	}
	c, err := Open(ctx, dir, nil, false)
	if err != nil {
		return err
	}
	if err := c.Resume(ctx, provider); !IsStatus(err, 404) {
		return err
	}
	return nil
}

// Running reports whether the daemon runs, without starting it.
func Running(ctx context.Context, dir string) bool {
	if !Installed(dir) {
		return false
	}
	_, err := run(ctx, dir, "providers")
	return err == nil
}

// ServiceInstalled reports whether the daemon starts at login.
func ServiceInstalled(ctx context.Context, dir string) bool {
	if !Installed(dir) {
		return false
	}
	raw, err := run(ctx, dir, "service status")
	var status struct {
		Installed bool `json:"installed"`
	}
	return err == nil && json.Unmarshal(raw, &status) == nil && status.Installed
}

// InstallService keeps the daemon running from login on, for every program
// that shares it.
func InstallService(ctx context.Context, dir string) error {
	_, err := run(ctx, dir, "service install")
	return err
}

// RemoveService undoes InstallService, also for every program.
func RemoveService(ctx context.Context, dir string) error {
	_, err := run(ctx, dir, "service remove")
	return err
}

// AdoptPrivate moves the logins of the daemon that vinted-cli 0.5 and older ran
// for itself in dir into the shared daemon, so nobody has to log in again. It
// stops that daemon first. used returns the sessions a profile still refers to,
// and keeps that so until unlock: a login the user replaced or logged out of is
// deleted instead, or it would come back. The caller has registered the providers, paused the ones in a cooldown,
// and deletes dir if nothing was kept. Calling again finishes an interrupted
// move.
//
// Remove this and the other Private functions, and oldService and
// retireOldService in package cli, once users of 0.5 have upgraded.
func AdoptPrivate(ctx context.Context, c *Client, dir string, used func() (ids []string, unlock func(), err error)) (kept []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	// The old CLI starts its daemon under this lock, so none can come back.
	startup, err := filelock.Acquire(ctx, filepath.Join(dir, "startup.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // Another command has just moved it.
	}
	if err != nil {
		return nil, err
	}
	defer filelock.Release(startup)
	if host, free, err := filelock.Try(filepath.Join(dir, "host.lock")); err != nil {
		return nil, err
	} else if free {
		filelock.Release(host)
	} else if err := stopPrivate(ctx, dir); err != nil {
		return nil, fmt.Errorf("stopping the previous session engine: %w", err)
	}
	if err := prunePrivate(dir, used); err != nil {
		return nil, err
	}
	moved, err := c.sdk.Adopt(ctx, dir)
	if err != nil {
		return nil, err
	}
	for _, s := range moved.Kept {
		kept = append(kept, s.ID+" ("+s.Reason+")")
	}
	return kept, nil
}

func prunePrivate(dir string, used func() (ids []string, unlock func(), err error)) error {
	ids, unlock, err := used()
	if err != nil {
		return err
	}
	defer unlock()
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		path := filepath.Join(dir, f.Name())
		if strings.HasSuffix(path, ".session-v2") && !slices.ContainsFunc(ids, func(id string) bool { return privateSession(dir, id) == path }) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// privateSession is the file of a session in the old daemon's vault.
func privateSession(dir, id string) string {
	return filepath.Join(dir, fmt.Sprintf("s-%x.session-v2", id))
}

// HasPrivateSession reports whether a session still is in the old vault.
func HasPrivateSession(dir, id string) bool {
	_, err := os.Stat(privateSession(dir, id))
	return err == nil
}

// PrivateRoute reports whether the old daemon certainly reached Vinted through
// proxy, "" being a direct connection. Its configuration tells whether there
// was a proxy. Which one, only the endpoint file of a running daemon tells, as
// a hash; after it stopped, nobody knows.
func PrivateRoute(dir, proxy string) bool {
	adapter, err := os.ReadFile(filepath.Join(dir, "adapters.json"))
	if err != nil {
		return false
	}
	if !bytes.Contains(adapter, []byte(`"proxy_env"`)) {
		return proxy == ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json"))
	if err != nil || proxy == "" {
		return false
	}
	var endpoint struct {
		Config string `json:"config"`
	}
	sum := sha256.Sum256(append(append(adapter, 0), proxy...))
	return json.Unmarshal(raw, &endpoint) == nil && endpoint.Config == hex.EncodeToString(sum[:])
}

func stopPrivate(ctx context.Context, dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json"))
	if err != nil {
		return err
	}
	var endpoint struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return err
	}
	old, err := sdk.FromDir(endpoint.URL, dir)
	if err != nil {
		return err
	}
	if err := old.Shutdown(ctx); err != nil {
		return err
	}
	// It first finishes a renewal it is in the middle of.
	host, err := filelock.Acquire(ctx, filepath.Join(dir, "host.lock"))
	if err != nil {
		return err
	}
	return filelock.Release(host)
}

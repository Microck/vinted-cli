package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Microck/vinted-cli/internal/cli"
)

const renewalPrompt = "keep this login alive in the background? [Y/n]"

// renewalHarness fakes the terminal. The harness's systemctl stands in for the
// service manager: Galleton writes its unit under the temp home and calls it.
func renewalHarness(t *testing.T, tty bool) *harness {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the renewal service tests use the systemd layout")
	}
	t.Setenv("CI", "")
	h := newHarness(t)
	t.Cleanup(cli.UsePromptTerminal(tty))
	return h
}

// serviceOn reports whether the shared engine's unit is written and enabled.
func (h *harness) serviceOn() bool {
	_, err := os.Stat(filepath.Join(h.home, "config", "systemd", "user", "galleton.service"))
	return err == nil && strings.Contains(h.systemctlCalls(), "--user enable galleton.service")
}

func TestLoginPromptEnablesRenewal(t *testing.T) {
	for _, answer := range []string{"\n", "y\n", "YES\n"} {
		h := renewalHarness(t, true)
		r := h.must(answer, "auth", "login", "--cookies", h.fake.cookieFile(t))
		if !strings.Contains(r.stderr, renewalPrompt) || !strings.Contains(r.stderr, "background renewal on") {
			t.Fatalf("answer %q: %s", answer, r.stderr)
		}
		if !h.serviceOn() {
			t.Fatalf("answer %q: not enabled: %s", answer, h.systemctlCalls())
		}
		if st := decode[map[string]any](t, r.stdout); st["logged_in"] != true {
			t.Fatalf("stdout must stay the login status: %s", r.stdout)
		}
	}
}

func TestLoginPromptNoPrintsHint(t *testing.T) {
	for _, answer := range []string{"n\n", "no\n", ""} {
		h := renewalHarness(t, true)
		r := h.must(answer, "auth", "login", "--cookies", h.fake.cookieFile(t))
		if !strings.Contains(r.stderr, renewalPrompt) || !strings.Contains(r.stderr, "run `vinted auth service enable` later to turn it on") {
			t.Fatalf("answer %q: %s", answer, r.stderr)
		}
		if h.systemctlCalls() != "" {
			t.Fatalf("answer %q installed the service: %s", answer, h.systemctlCalls())
		}
	}
}

func TestLoginDoesNotAskWithoutATerminalOrInCI(t *testing.T) {
	cases := map[string]func(t *testing.T) (*harness, []string){
		"no-input": func(t *testing.T) (*harness, []string) {
			h := renewalHarness(t, true)
			return h, []string{"--no-input"}
		},
		"not a terminal": func(t *testing.T) (*harness, []string) {
			h := renewalHarness(t, false)
			return h, nil
		},
		"ci": func(t *testing.T) (*harness, []string) {
			h := renewalHarness(t, true)
			t.Setenv("CI", "true")
			return h, nil
		},
		"no-service": func(t *testing.T) (*harness, []string) {
			h := renewalHarness(t, true)
			return h, []string{"--no-service"}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h, extra := setup(t)
			r := h.must("y\n", append([]string{"auth", "login", "--cookies", h.fake.cookieFile(t)}, extra...)...)
			if strings.Contains(r.stderr, renewalPrompt) || h.systemctlCalls() != "" {
				t.Fatalf("asked or installed: %s %s", r.stderr, h.systemctlCalls())
			}
		})
	}
}

func TestLoginServiceFlagEnablesWithoutAsking(t *testing.T) {
	h := renewalHarness(t, false)
	r := h.must("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--no-input", "--service")
	if strings.Contains(r.stderr, renewalPrompt) || !h.serviceOn() {
		t.Fatalf("%s %s", r.stderr, h.systemctlCalls())
	}
	if r := h.run("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--service", "--no-service"); r.code != 2 || !strings.Contains(r.stderr, "exclusive") {
		t.Fatalf("both flags: %d %s", r.code, r.stderr)
	}
}

func TestLoginSkipsThePromptWhenRenewalIsInstalled(t *testing.T) {
	h := renewalHarness(t, true)
	h.must("\n", "auth", "login", "--cookies", h.fake.cookieFile(t))
	before := h.systemctlCalls()
	r := h.must("\n", "auth", "login", "--cookies", h.fake.cookieFile(t))
	if strings.Contains(r.stderr, renewalPrompt) || strings.Contains(strings.TrimPrefix(h.systemctlCalls(), before), "enable") {
		t.Fatalf("asked again: %s %s", r.stderr, h.systemctlCalls())
	}
}

// setRefreshExpiry rewrites the stored refresh token expiry, recorded as
// issued now, after any renewal the engine has made.
func (h *harness) setRefreshExpiry(at time.Time) {
	h.t.Helper()
	h.setRefresh(time.Now(), at)
}

func (h *harness) setRefresh(issued, expires time.Time) {
	h.t.Helper()
	raw, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		h.t.Fatal(err)
	}
	for key, at := range map[string]time.Time{"refresh_expires": expires, "refresh_issued": issued} {
		re := regexp.MustCompile(`(?m)^` + key + ` = .*$`)
		if !re.Match(raw) {
			h.t.Fatalf("no %s in credentials.toml:\n%s", key, raw)
		}
		raw = re.ReplaceAll(raw, []byte(key+" = "+at.UTC().Format(time.RFC3339Nano)))
	}
	if err := os.WriteFile(h.credentialsFile(), raw, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func renewalCheck(t *testing.T, h *harness) map[string]any {
	t.Helper()
	rep := decode[struct {
		OK     bool             `json:"ok"`
		Checks []map[string]any `json:"checks"`
	}](t, h.must("", "doctor").stdout)
	if !rep.OK {
		t.Fatalf("a renewal warning must not fail doctor: %+v", rep)
	}
	for _, c := range rep.Checks {
		if c["name"] == "renewal" {
			return c
		}
	}
	return nil
}

func TestRenewalWarningThresholds(t *testing.T) {
	h := renewalHarness(t, false)
	h.must("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--no-service")
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["refresh_expires"] == nil || st["warning"] != nil {
		t.Fatalf("a fresh 7-day login: %v", st)
	}
	for _, c := range []struct {
		in   time.Duration
		warn bool
	}{{72 * time.Hour, false}, {49 * time.Hour, false}, {47 * time.Hour, true}, {time.Hour, true}, {-time.Hour, true}} {
		h.setRefreshExpiry(time.Now().Add(c.in))
		r := h.must("", "auth", "status")
		st := decode[map[string]any](t, r.stdout)
		if got := st["warning"] != nil; got != c.warn || strings.Contains(r.stderr, "vinted: warning:") != c.warn {
			t.Fatalf("expiry in %s: warning %v, want %v: %v %s", c.in, got, c.warn, st, r.stderr)
		}
		check := renewalCheck(t, h)
		if (check != nil) != c.warn || (check != nil && (check["ok"] != true || check["warning"] != true)) {
			t.Fatalf("doctor, expiry in %s: %v", c.in, check)
		}
	}
	// An installed service keeps the login alive: no warning.
	h.must("", "auth", "service", "enable")
	h.setRefreshExpiry(time.Now().Add(time.Hour))
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["warning"] != nil {
		t.Fatalf("warned with the service installed: %v", st)
	}
	if c := renewalCheck(t, h); c != nil {
		t.Fatalf("doctor warned with the service installed: %v", c)
	}
}

// A renewal by the engine issues a new refresh token: the recorded expiry
// moves forward by the recorded lifetime and the warning clears.
func TestEngineRenewalMovesTheRefreshExpiry(t *testing.T) {
	h := renewalHarness(t, false)
	h.must("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--no-service")
	h.setRefresh(time.Now().Add(-167*time.Hour), time.Now().Add(time.Hour))
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["warning"] == nil {
		t.Fatalf("no warning an hour before expiry: %v", st)
	}
	h.must("", "auth", "refresh")
	st := decode[map[string]any](t, h.must("", "auth", "status").stdout)
	exp, _ := time.Parse(time.RFC3339, st["refresh_expires"].(string))
	if st["warning"] != nil || time.Until(exp) < 160*time.Hour {
		t.Fatalf("renewal did not move the expiry: %v", st)
	}
}

// The service is shared, so turning it off says what else that ends. The login
// stays.
func TestDisableRemovesTheSharedServiceAndSaysSo(t *testing.T) {
	h := renewalHarness(t, false)
	h.must("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--service")
	if st := decode[map[string]any](t, h.must("", "auth", "service", "status").stdout); st["startup_installed"] != true {
		t.Fatalf("status with the service: %v", st)
	}
	r := h.must("", "auth", "service", "disable")
	if st := decode[map[string]any](t, r.stdout); st["startup_installed"] != false || !strings.Contains(r.stderr, "every CLI") {
		t.Fatalf("disable: %v\n%s", st, r.stderr)
	}
	h.must("", "me", "show")
}

// A failed enable from the login leaves no unit file behind, so the next
// login asks again instead of reading a half-installed service as on.
func TestFailedEnableFromLoginIsNotInstalled(t *testing.T) {
	h := renewalHarness(t, true)
	if err := os.WriteFile(filepath.Join(h.home, "systemctl.fails"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r := h.must("\n", "auth", "login", "--cookies", h.fake.cookieFile(t))
		if !strings.Contains(r.stderr, renewalPrompt) || !strings.Contains(r.stderr, "background renewal could not be enabled") {
			t.Fatal(r.stderr)
		}
	}
	if r := h.run("", "auth", "login", "--cookies", h.fake.cookieFile(t), "--service"); r.code == 0 {
		t.Fatalf("--service: %d %s", r.code, r.stderr)
	}
}

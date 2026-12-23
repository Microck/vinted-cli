package cli_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sdk "github.com/Microck/galleton/client"
	"github.com/Microck/galleton/cookiefile"

	"github.com/Microck/vinted-cli/internal/filelock"
	"github.com/Microck/vinted-cli/internal/testutil"
	"github.com/Microck/vinted-cli/internal/vinted"
)

// oldProvider is the definition vinted-cli 0.5 gave its own Galleton for a
// site at VINTED_BASE_URL. Moving a session needs the same credential rules in
// the new definition, so this must stay as it was.
const oldProvider = `{
  "name": "%[4]s", "kind": "http", "origins": ["%[1]s"],
  "refresh_url": "%[1]s/web/api/auth/refresh", "refresh_method": "POST",
  "refresh_headers": %[2]s,
  "body_format": "json",
  "response": {"expires_in_pointer": "/expires_in", "require_set_cookie": true},
  "refresh_interval_seconds": 3600, "refresh_before_seconds": 300,
  "protected_cookies": ["access_token_web", "refresh_token_web"],
  "block_signatures": [
    {"status": [200, 403], "body_contains": "captcha-delivery.com"},
    {"status": [403, 503], "header": "Cf-Mitigated", "header_contains": "challenge"},
    {"status": [403], "not_json": true}
  ],
  "min_interval_ms": 0, "keep_alive": true,
  "max_request_body_bytes": 11534336, "max_response_body_bytes": 16777216,
  "allow_http_loopback": true%[3]s
}`

const oldSession = "vinted-0123456789abcdef-0011223344556677"

// oldLogin leaves the machine as vinted-cli 0.5 did after a login: its own
// Galleton v0.1.3, still running, with the session in it.
func (h *harness) oldLogin(proxy string) (dir string, exited <-chan struct{}) {
	t := h.t
	t.Helper()
	dir = filepath.Join(h.home, "config", "vinted-cli", "galleton")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The refresh headers come from the browser version the CLI imitates.
	var now struct {
		Headers json.RawMessage `json:"refresh_headers"`
	}
	raw, err := vinted.ProviderConfig(h.fake.srv.URL, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &now); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "adapters.json")
	proxyField := ""
	if proxy != "" {
		proxyField = `, "proxy_env": "VINTED_GALLETON_PROXY"`
	}
	if err := os.WriteFile(config, fmt.Appendf(nil, `{"providers": [%s, %s]}`,
		// The old CLI wrote every site. The second one leads to the fake too.
		fmt.Sprintf(oldProvider, h.fake.srv.URL, now.Headers, proxyField, "vinted-custom"),
		fmt.Sprintf(oldProvider, h.fake.srv.URL, now.Headers, proxyField, "vinted-de")), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := buildEngine(t, "v0.1.3")
	if out, err := exec.Command(engine, "init", "--dir", dir).CombinedOutput(); err != nil {
		t.Fatalf("init: %v: %s", err, out)
	}
	host, free, err := filelock.Try(filepath.Join(dir, "host.lock"))
	if err != nil || !free {
		t.Fatal(free, err)
	}
	cmd := exec.Command(engine, "serve", "--dir", dir, "--config", config, "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), "VINTED_GALLETON_PROXY="+proxy)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	base := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			if rest, ok := strings.CutPrefix(lines.Text(), "Galleton listening on "); ok {
				base <- "http://" + strings.Fields(rest)[0]
			}
		}
		_ = cmd.Wait()
		filelock.Release(host)
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})
	var url string
	select {
	case url = <-base:
	case <-done:
		t.Fatal("Galleton v0.1.3 did not start")
	}
	adapter, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf(`{"url":"%s","version":"v0.1.3","config":"%x"}`, url, sha256.Sum256([]byte(string(adapter)+"\x00"+proxy)))
	if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(endpoint), 0o600); err != nil {
		t.Fatal(err)
	}
	c := oldClient(t, dir)
	cookies, err := os.Open(h.fake.cookieFile(t))
	if err != nil {
		t.Fatal(err)
	}
	defer cookies.Close()
	export, err := vinted.ReadCookieExport(cookies, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connect(context.Background(), oldSession, sdk.Credentials{Provider: "vinted-custom", CookieOrigin: h.fake.srv.URL, Cookies: export.For(h.fake.srv.URL)}); err != nil {
		t.Fatal(err)
	}
	// The engine renews an imported session at once.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if s, err := c.Status(context.Background(), oldSession); err == nil && !s.LastRefresh.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the old engine did not renew the session")
		}
	}
	creds := fmt.Sprintf("[profiles.default]\ngalleton_id = '%s'\nuser_id = %d\nlogin = 'seller'\n", oldSession, fakeUserID)
	if err := os.WriteFile(h.credentialsFile(), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, done
}

// oldUnit writes the login service of vinted-cli 0.5 for its engine in dir.
func (h *harness) oldUnit(dir string) string {
	h.t.Helper()
	sum := sha256.Sum256([]byte(dir))
	unit := filepath.Join(h.home, ".config", "systemd", "user", fmt.Sprintf("vinted-session-%x.service", sum[:8]))
	if runtime.GOOS == "darwin" {
		unit = filepath.Join(h.home, "Library", "LaunchAgents", fmt.Sprintf("dev.micr.vinted-session-%x.plist", sum[:8]))
	}
	if err := os.MkdirAll(filepath.Dir(unit), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=vinted auth service run\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return unit
}

// Updating from 0.5 keeps the login: the first command that needs it moves it
// into the shared engine, with nobody logging in again.
func TestUpdateMovesTheOldLogin(t *testing.T) {
	h := newHarness(t)
	// The proxy was named by a variable then and is stored with the site now.
	proxy, relayed := testutil.ForwardProxy(t)
	t.Setenv("VINTED_PROXY", proxy.URL)
	dir, exited := h.oldLogin(proxy.URL)
	unit := h.oldUnit(dir)
	renewals := h.fake.refreshCount()
	// Looking neither moves the login nor hides it.
	h.must("", "auth", "service", "status")
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["logged_in"] != true {
		t.Fatalf("status after the update: %v", st)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	before := relayed.Load()
	h.must("", "me", "show")
	if relayed.Load() == before {
		t.Fatal("the moved session does not use the proxy")
	}
	if n := h.fake.refreshCount(); n != renewals {
		t.Fatalf("the move renewed the session %d time(s)", n-renewals)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the old engine still runs")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the old directory is still there: %v", err)
	}
	sessions, err := h.engineClient().List(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != oldSession {
		t.Fatalf("shared sessions %+v, %v", sessions, err)
	}
	// Unattended renewal stays on, with the shared service.
	if runtime.GOOS != "linux" {
		return
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("the old service is still there: %v", err)
	}
	if !strings.Contains(h.systemctlCalls(), "--user disable --now "+filepath.Base(unit)) || !h.serviceOn() {
		t.Fatalf("services: %s", h.systemctlCalls())
	}
}

// A cooldown holds the shared engine before the due session arrives in it.
func TestUpdateKeepsTheCooldown(t *testing.T) {
	h := newHarness(t)
	h.fake.setTokenLife(2 * time.Second)
	dir, _ := h.oldLogin("")
	h.setCooldown(strings.TrimPrefix(h.fake.srv.URL, "http://"))
	// The old engine knew of the cooldown too.
	c := oldClient(t, dir)
	if _, err := c.Pause(context.Background(), "vinted-custom", 6*3600); err != nil {
		t.Fatal(err)
	}
	renewals := h.fake.refreshCount()
	time.Sleep(2 * time.Second)
	h.must("", "auth", "service", "enable") // Any command that connects.
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the login did not move: %v", err)
	}
	if until := h.pausedUntil(); until == nil || time.Until(*until) < 5*time.Hour {
		t.Fatalf("engine pause %v, want about 6h", until)
	}
	time.Sleep(time.Second)
	if n := h.fake.refreshCount(); n != renewals {
		t.Fatalf("the engines renewed %d time(s) during the cooldown", n-renewals)
	}
}

// A move that cannot happen says where the login still is, and the next
// command does it.
func TestFailedUpdateKeepsTheOldLogin(t *testing.T) {
	h := newHarness(t)
	dir, _ := h.oldLogin("")
	endpoint := filepath.Join(dir, "endpoint.json")
	saved, err := os.ReadFile(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(endpoint); err != nil {
		t.Fatal(err)
	}
	if r := h.run("", "me", "show"); r.code == 0 || !strings.Contains(r.stderr, dir) {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if err := os.WriteFile(endpoint, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	h.must("", "me", "show")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the old directory is still there: %v", err)
	}
	if h.systemctlCalls() != "" {
		t.Fatalf("installed a service nobody asked for: %s", h.systemctlCalls())
	}
}

// The old engine's proxy is not part of what Galleton compares, so an update
// whose first command runs with another one must not move the login to it.
func TestUpdateNeverChangesTheProxy(t *testing.T) {
	h := newHarness(t)
	proxy, _ := testutil.ForwardProxy(t)
	other, _ := testutil.ForwardProxy(t)
	dir, exited := h.oldLogin(proxy.URL)
	refused := func(when, proxy string) {
		t.Helper()
		t.Setenv("VINTED_PROXY", proxy)
		sent := h.fake.requestCount()
		if r := h.run("", "me", "show"); r.code != 2 || !strings.Contains(r.stderr, "--change-proxy") || h.fake.requestCount() != sent {
			t.Fatalf("%s: exit %d\n%s", when, r.code, r.stderr)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
	}
	refused("without the proxy", "")
	refused("with another proxy", other.URL)
	select {
	case <-exited:
		t.Fatal("a refused command stopped the old engine")
	default:
	}
	// Once the old engine stopped, nothing tells which proxy it used.
	stopOld(t, dir, exited)
	refused("after the engine stopped", proxy.URL)
	h.must("", "auth", "refresh", "--change-proxy")
	h.must("", "me", "show")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the confirmed login did not move: %v", err)
	}
}

func TestUpdateDoesNotStartUsingAProxy(t *testing.T) {
	h := newHarness(t)
	dir, exited := h.oldLogin("")
	stopOld(t, dir, exited)
	proxy, relayed := testutil.ForwardProxy(t)
	t.Setenv("VINTED_PROXY", proxy.URL)
	if r := h.run("", "me", "show"); r.code != 2 || relayed.Load() != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	t.Setenv("VINTED_PROXY", "")
	h.must("", "me", "show")
}

// stopOld ends the old engine the way its host does when it is idle.
func stopOld(t *testing.T, dir string, exited <-chan struct{}) {
	t.Helper()
	c := oldClient(t, dir)
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-exited
	if err := os.Remove(filepath.Join(dir, "endpoint.json")); err != nil {
		t.Fatal(err)
	}
}

// A service that could not be stopped would start the old engine again, so its
// file has to stay for the next attempt.
func TestUpdateKeepsAServiceThatDidNotStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no fake schtasks")
	}
	h := newHarness(t)
	dir, _ := h.oldLogin("")
	unit := h.oldUnit(dir)
	fails := filepath.Join(h.home, "stop.fails")
	if err := os.WriteFile(fails, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := h.must("", "me", "show"); !strings.Contains(r.stderr, "background renewal could not be moved") {
		t.Fatalf("no warning: %s", r.stderr)
	}
	if _, err := os.Stat(unit); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fails); err != nil {
		t.Fatal(err)
	}
	if r := h.must("", "me", "show"); r.stderr != "" {
		t.Fatalf("still warns: %s", r.stderr)
	}
	for _, path := range []string{unit, dir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s is still there: %v", path, err)
		}
	}
}

// A login that another command saves while this one is moving things is not
// taken for one that no profile uses.
func TestUpdateKeepsALoginSavedMeanwhile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no fake schtasks")
	}
	h := newHarness(t)
	dir, _ := h.oldLogin("")
	h.oldUnit(dir)
	saved, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.home, "new-credentials"), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.credentialsFile(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.must("", "auth", "service", "enable")
	h.must("", "me", "show")
}

// Background renewal is not lost when the shared service cannot be installed
// at once: the login works, and later commands try again.
func TestUpdateRetriesTheService(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("checks the systemd layout")
	}
	for _, disable := range []bool{false, true} {
		h := newHarness(t)
		dir, _ := h.oldLogin("")
		unit := h.oldUnit(dir)
		fails := filepath.Join(h.home, "systemctl.fails")
		if err := os.WriteFile(fails, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if r := h.must("", "me", "show"); !strings.Contains(r.stderr, "background renewal could not be moved") {
				t.Fatalf("no warning: %s", r.stderr)
			}
		}
		if err := os.Remove(fails); err != nil {
			t.Fatal(err)
		}
		if disable {
			h.must("", "auth", "service", "disable")
		}
		if r := h.must("", "me", "show"); r.stderr != "" {
			t.Fatalf("still warns: %s", r.stderr)
		}
		status := decode[map[string]any](t, h.must("", "auth", "service", "status").stdout)
		if status["startup_installed"] != !disable {
			t.Fatalf("disable %v: %v", disable, status)
		}
		for _, path := range []string{unit, dir} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("%s is still there: %v", path, err)
			}
		}
	}
}

// A login the shared engine cannot take stays in the old directory. Logging
// out, or in again, deletes it there too, and nothing brings it back.
func TestLoginKeptInTheOldEngineIsDeleted(t *testing.T) {
	for _, again := range [][]string{{"auth", "logout"}, {"auth", "login"}} {
		for _, failure := range []string{"kept", "failed"} {
			t.Run(again[1]+" after "+failure, func(t *testing.T) {
				h := newHarness(t)
				dir, _ := h.oldLogin("")
				endpoint := filepath.Join(dir, "endpoint.json")
				saved, err := os.ReadFile(endpoint)
				if err != nil {
					t.Fatal(err)
				}
				if failure == "kept" {
					// A session of that ID, but another login, is in the way.
					h.occupy(oldSession)
				} else if err := os.Remove(endpoint); err != nil {
					t.Fatal(err)
				}
				h.run("", "me", "show")
				if _, err := os.Stat(dir); err != nil {
					t.Fatalf("the old login is gone: %v", err)
				}
				args := again
				if again[1] == "login" {
					args = append(args, "--cookies", h.fake.cookieFile(t))
				}
				r := h.run("", args...)
				if failure == "failed" {
					if r.code == 0 {
						t.Fatal("claimed success with the old login in place")
					}
					if err := os.WriteFile(endpoint, saved, 0o600); err != nil {
						t.Fatal(err)
					}
					// Logout is retried by the next command that connects.
					if again[1] == "login" {
						h.must("", args...)
					}
				} else if r.code != 0 {
					t.Fatalf("exit %d\n%s", r.code, r.stderr)
				}
				h.must("", "auth", "service", "enable") // Any command that connects.
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("the old login is still there: %v", err)
				}
				sessions, err := h.engineClient().List(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				for _, s := range sessions {
					if s.ID == oldSession {
						t.Fatal("the old login came back")
					}
				}
				if want := map[string]int{"login": 1, "logout": 0}[again[1]]; len(sessions) != want {
					t.Fatalf("%d sessions, want %d", len(sessions), want)
				}
			})
		}
	}
}

// occupy puts another session under id into the shared engine.
func (h *harness) occupy(id string) {
	h.t.Helper()
	h.startEngine()
	c := h.engineClient()
	raw, err := vinted.ProviderConfig(h.fake.srv.URL, "", 0, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := c.Register(context.Background(), raw, false); err != nil {
		h.t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	in := sdk.Credentials{Provider: "vinted-custom", CookieOrigin: h.fake.srv.URL, AccessExpiresAt: &expires, Cookies: []cookiefile.Cookie{{Name: "refresh_token_web", Value: "other", Path: "/"}}}
	if _, err := c.Connect(context.Background(), id, in); err != nil {
		h.t.Fatal(err)
	}
}

func oldClient(t *testing.T, dir string) *sdk.Client {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ep struct{ URL string }
	if err := json.Unmarshal(raw, &ep); err != nil {
		t.Fatal(err)
	}
	c, err := sdk.FromDir(ep.URL, dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Removing the only profile of a site before the first move: that site is not
// registered any more, and its login must be deleted all the same.
func TestRemovedProfileLeavesNothingInTheOldEngine(t *testing.T) {
	h := newHarness(t)
	dir, _ := h.oldLogin("")
	const other = "vinted-0123456789abcdef-8899aabbccddeeff"
	expires := time.Now().Add(time.Hour)
	in := sdk.Credentials{Provider: "vinted-de", CookieOrigin: h.fake.srv.URL, AccessExpiresAt: &expires, Cookies: []cookiefile.Cookie{{Name: "refresh_token_web", Value: "other", Path: "/"}}}
	if _, err := oldClient(t, dir).Connect(context.Background(), other, in); err != nil {
		t.Fatal(err)
	}
	creds, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	creds = fmt.Appendf(creds, "\n[profiles.other]\ngalleton_id = '%s'\nuser_id = 2\nlogin = 'other'\n", other)
	if err := os.WriteFile(h.credentialsFile(), creds, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := h.must("", "profile", "remove", "other", "--yes"); r.stderr != "" {
		t.Fatalf("stderr: %s", r.stderr)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the removed login is still there: %v", err)
	}
	h.must("", "me", "show") // The active profile's login moved.
}

// Turning the old service off needs neither a download nor a move.
func TestDisableRemovesTheOldServiceWithoutGalleton(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("checks the systemd layout")
	}
	h := newBareHarness(t)
	dir := filepath.Join(h.home, "config", "vinted-cli", "galleton")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	unit := h.oldUnit(dir)
	h.must("", "auth", "service", "disable")
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("the old service is still there: %v", err)
	}
	if _, err := os.Stat(h.engineDir()); !os.IsNotExist(err) {
		t.Fatalf("disable set Galleton up: %v", err)
	}
}

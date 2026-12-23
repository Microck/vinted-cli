package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sdk "github.com/Microck/galleton/client"

	"github.com/Microck/vinted-cli/internal/cli"
	"github.com/Microck/vinted-cli/internal/testutil"
)

// engineClient connects to the session engine a command left running (it
// stays up for a short idle grace after the last command).
func (h *harness) engineClient() *sdk.Client {
	h.t.Helper()
	raw, err := os.ReadFile(filepath.Join(h.engineDir(), "endpoint.json"))
	if err != nil {
		h.t.Fatalf("the session engine is not running: %v", err)
	}
	var ep struct{ URL string }
	if err := json.Unmarshal(raw, &ep); err != nil {
		h.t.Fatal(err)
	}
	c, err := sdk.FromDir(ep.URL, h.engineDir())
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func TestBrowserImportRejectsMismatchedAccount(t *testing.T) {
	h := newHarness(t)
	first := decode[map[string]any](t, h.login().stdout)["session_id"].(string)
	before, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	err = cli.BrowserImportForTest(h.fake.cookieFile(t), fakeUserID+1)
	if err == nil || !strings.Contains(err.Error(), "different account") {
		t.Fatalf("expected mismatched account error, got %v", err)
	}
	after, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("mismatch changed stored profile")
	}
	sessions, err := h.engineClient().List(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != first {
		t.Fatalf("unexpected sessions after mismatched login: %v, %v", sessions, err)
	}
}

func (h *harness) pausedUntil() *time.Time {
	h.t.Helper()
	providers, err := h.engineClient().Providers(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, p := range providers {
		if p.Name == "vinted-custom" {
			return p.PausedUntil
		}
	}
	h.t.Fatal("the engine has no provider for the fake site")
	return nil
}

// A block seen on an account request pauses the session engine too, so it
// renews nothing while the site blocks; clearing the cooldown lifts both.
func TestBlockPausesTheEngineUntilCooldownClear(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setBlock("/api/v2/users/current", datadomeBlock(t))
	if r := h.run("", "me", "show"); r.code != 5 {
		t.Fatalf("blocked me show: exit %d\n%s", r.code, r.stderr)
	}
	until := h.pausedUntil()
	if until == nil || time.Until(*until) < 5*time.Hour {
		t.Fatalf("engine pause %v, want about 6h", until)
	}
	h.fake.setBlock("", nil)
	h.must("", "cooldown", "clear", "--yes")
	if until := h.pausedUntil(); until != nil {
		t.Fatalf("engine still paused until %v after cooldown clear", until)
	}
	h.must("", "me", "show")
}

// setCooldown writes a cooldown for host, as another process records one.
func (h *harness) setCooldown(host string) {
	h.t.Helper()
	path := filepath.Join(h.home, "state", "vinted-cli", "throttle.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	until := time.Now().Add(6 * time.Hour).UTC().Format(time.RFC3339)
	st := `{"sites":{"` + host + `":{"blocked_until":"` + until + `","block_cause":"test"}}}`
	if err := os.WriteFile(path, []byte(st), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// A cooldown on another custom site does not pause this site's engine
// provider: every custom host shares the provider name.
func TestOtherCustomSiteCooldownLeavesTheEngineRunning(t *testing.T) {
	h := newHarness(t)
	h.setCooldown("127.0.0.2:1")
	h.login()
	if until := h.pausedUntil(); until != nil {
		t.Fatalf("engine paused until %v for another site's cooldown", until)
	}
	h.must("", "me", "show")
}

// engineUp reports a published engine endpoint without running a command.
func (h *harness) engineUp() bool {
	_, err := os.Stat(filepath.Join(h.engineDir(), "endpoint.json"))
	return err == nil
}

func (h *harness) engineRunning() bool {
	h.t.Helper()
	return decode[map[string]any](h.t, h.must("", "auth", "service", "status").stdout)["running"] == true
}

// startEngine starts the shared engine the way another CLI does, which knows
// nothing of Vinted's cooldowns.
func (h *harness) startEngine() {
	h.t.Helper()
	if out, err := exec.Command(filepath.Join(h.engineDir(), "bin", "galleton"), "up", "--dir", h.engineDir()).CombinedOutput(); err != nil {
		h.t.Fatalf("galleton up: %v: %s", err, out)
	}
}

// The engine renews due sessions the moment it starts, and any program can
// start it. A block seen while it is stopped must already hold then.
func TestBlockHoldsAStoppedEngine(t *testing.T) {
	h := newHarness(t)
	h.fake.setTokenLife(2 * time.Second)
	h.login()
	h.stopEngine()
	time.Sleep(2 * time.Second) // The session is due now.
	renewals := h.fake.refreshCount()
	h.fake.setBlock("/catalog", datadomeBlock(t))
	if r := h.run("", "search", "nike"); r.code != 5 || strings.Contains(r.stderr, "could not be paused") {
		t.Fatalf("blocked search: exit %d\n%s", r.code, r.stderr)
	}
	h.fake.setBlock("", nil)
	h.startEngine()
	if until := h.pausedUntil(); until == nil || time.Until(*until) < 5*time.Hour {
		t.Fatalf("engine pause %v, want about 6h", until)
	}
	time.Sleep(time.Second)
	if n := h.fake.refreshCount(); n != renewals {
		t.Fatalf("the engine renewed %d time(s) during the cooldown", n-renewals)
	}
	h.must("", "cooldown", "clear", "--yes")
	h.must("", "me", "show")
}

// A cooldown the engine does not know of, as after a failed pause, reaches it
// before a command starts it.
func TestCooldownIsCarriedBeforeTheEngineStarts(t *testing.T) {
	h := newHarness(t)
	h.fake.setTokenLife(2 * time.Second)
	h.login()
	h.stopEngine()
	time.Sleep(2 * time.Second)
	renewals := h.fake.refreshCount()
	h.setCooldown(strings.TrimPrefix(h.fake.srv.URL, "http://"))
	h.must("", "auth", "service", "enable") // Any command that connects.
	if until := h.pausedUntil(); until == nil {
		t.Fatal("the engine started without the running cooldown")
	}
	time.Sleep(time.Second)
	if n := h.fake.refreshCount(); n != renewals {
		t.Fatalf("the engine renewed %d time(s) during the cooldown", n-renewals)
	}
}

// A request_interval that stops every request stops the engine's renewals
// too: no command starts the engine with it.
func TestBadRequestIntervalKeepsTheEngineStopped(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.stopEngine()
	cfg := filepath.Join(h.home, "config", "vinted-cli", "config.toml")
	if err := os.WriteFile(cfg, []byte("request_interval = \"10ms\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := h.run("", "me", "show"); r.code != 2 {
		t.Fatalf("me show with a bad interval: exit %d\n%s", r.code, r.stderr)
	}
	if h.engineRunning() {
		t.Fatal("the session engine started with a request_interval every request refuses")
	}
}

// A session keeps the egress it was saved with: a command with another proxy is
// refused until the user moves the session.
func TestEngineRefusesADifferentProxy(t *testing.T) {
	h := newHarness(t)
	h.login()
	proxy, relayed := testutil.ForwardProxy(t)
	t.Setenv("VINTED_PROXY", proxy.URL)
	sent := h.fake.requestCount()
	r := h.run("", "me", "show")
	if r.code == 0 || !strings.Contains(r.stderr, "different proxy") || h.fake.requestCount() != sent {
		t.Fatalf("used an engine with another egress: exit %d\n%s", r.code, r.stderr)
	}
	h.must("", "auth", "refresh", "--change-proxy")
	h.must("", "me", "show")
	if got, want := relayed.Load(), int64(h.fake.requestCount()-sent); got != want {
		t.Fatalf("proxy relayed %d of %d requests", got, want)
	}
	// In the config, setting the proxy is the user's change.
	t.Setenv("VINTED_PROXY", "")
	h.must("", "config", "set", "proxy", proxy.URL)
	h.must("", "me", "show")
	h.must("", "config", "set", "proxy", "")
	before := relayed.Load()
	h.must("", "me", "show")
	if relayed.Load() != before {
		t.Fatal("the session still uses the proxy that was removed from the config")
	}
}

func TestAuthServiceStatus(t *testing.T) {
	h := newHarness(t)
	if h.engineRunning() {
		t.Fatal("running before any login")
	}
	h.login()
	if !h.engineRunning() {
		t.Fatal("not running after a login")
	}
	h.stopEngine()
	if h.engineRunning() {
		t.Fatal("status started the engine")
	}
	// The vault outlives the engine: the next command restarts it.
	h.must("", "me", "show")
}

// Only a command that needs the login may download Galleton.
func TestNothingButALoginSetsTheEngineUp(t *testing.T) {
	h := newBareHarness(t)
	for _, args := range [][]string{
		{"--version"}, {"--help"}, {"auth", "status"}, {"auth", "status", "--check"}, {"auth", "logout"}, {"search", "pixel"},
		{"auth", "service", "status"}, {"auth", "service", "disable"}, {"cooldown", "clear", "--yes"}, {"config", "set", "proxy", ""}, {"watch", "check"},
	} {
		h.must("", args...)
	}
	// A saved login whose engine is gone is no login, and nothing to delete.
	creds := "[profiles.default]\ngalleton_id = 'vinted-gone'\nuser_id = 1\nlogin = 'x'\n"
	if err := os.WriteFile(h.credentialsFile(), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["logged_in"] != false {
		t.Fatalf("status without an engine: %v", st)
	}
	if r := h.run("", "me", "show"); r.code != 3 || !strings.Contains(r.stderr, "auth login") {
		t.Fatalf("me show without an engine: exit %d\n%s", r.code, r.stderr)
	}
	h.must("", "auth", "logout")
	if _, err := os.Stat(h.engineDir()); !os.IsNotExist(err) {
		t.Fatalf("a command set Galleton up: %v", err)
	}
}

// A new login is imported beside the current session and replaces it only
// once it works: a rejected one leaves the profile on its old session, and a
// good one removes the old session from the engine.
func TestReloginReplacesTheSessionOnlyWhenTheNewOneWorks(t *testing.T) {
	h := newHarness(t)
	first := decode[map[string]any](t, h.login().stdout)["session_id"].(string)

	bad := filepath.Join(t.TempDir(), "spent.txt")
	if err := os.WriteFile(bad, []byte("access_token_web=x; refresh_token_web=spent-refresh-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := h.run("", "auth", "login", "--cookies", bad); r.code != 3 {
		t.Fatalf("login with a spent token: exit %d\n%s", r.code, r.stderr)
	}
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["session_id"] != first {
		t.Fatalf("a rejected login replaced the session: %v", st)
	}
	h.must("", "me", "show")

	second := decode[map[string]any](t, h.login().stdout)["session_id"].(string)
	if second == first {
		t.Fatal("a new login reused the old session id")
	}
	sessions, err := h.engineClient().List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != second {
		t.Fatalf("engine sessions after relogin: %+v", sessions)
	}
	h.must("", "me", "show")
}

// Vinted can send a partitioned or non-standard cookie that the engine cannot
// store. It is not part of the login, so neither a renewal nor an ordinary
// request carrying one may end the Session.
func TestUnsupportedCookiesKeepTheSession(t *testing.T) {
	for _, path := range []string{"/web/api/auth/refresh", "/api/"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			h.fake.setExtraCookies(path,
				"tracker=x; Path=/; Secure; SameSite=None; Partitioned",
				`weird="a"b"; Path=/`)
			h.login()
			h.must("", "me", "show")
			h.must("", "auth", "refresh")
			h.must("", "me", "show")
			if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["logged_in"] != true {
				t.Fatalf("session after unsupported cookies: %v", st)
			}
		})
	}
}

// A block on the engine's own renewal starts the shared cooldown and the
// engine pause, the same as a block the CLI saw on one of its requests.
func TestBlockedEngineRenewalStartsTheCooldown(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setBlock("/web/api/auth/refresh", datadomeBlock(t))
	r := h.run("", "auth", "refresh")
	if r.code != 5 || !strings.Contains(r.stderr, "renewal") {
		t.Fatalf("blocked renewal: exit %d\n%s", r.code, r.stderr)
	}
	if cd := decode[map[string]any](t, h.must("", "cooldown").stdout); cd["blocked"] != true {
		t.Fatalf("no cooldown after a blocked renewal: %v", cd)
	}
	if until := h.pausedUntil(); until == nil {
		t.Fatal("the engine was not paused after its renewal was blocked")
	}
}

// Datadome can answer a renewal with its challenge page and HTTP 200: that is
// a block, not a renewal that broke the session.
func TestEngineRenewalChallengeServedWith200IsABlock(t *testing.T) {
	h := newHarness(t)
	id := decode[map[string]any](t, h.login().stdout)["session_id"].(string)
	h.fake.setBlock("/web/api/auth/refresh", &fakeBlock{status: http.StatusOK, body: fixture(t, "datadome_403.html")})
	if r := h.run("", "auth", "refresh"); r.code != 5 {
		t.Fatalf("200 challenge on renewal: exit %d\n%s", r.code, r.stderr)
	}
	if cd := decode[map[string]any](t, h.must("", "cooldown").stdout); cd["blocked"] != true {
		t.Fatalf("no cooldown after a 200 challenge: %v", cd)
	}
	if until := h.pausedUntil(); until == nil {
		t.Fatal("the engine was not paused after a 200 challenge")
	}
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["session_id"] != id || st["logged_in"] != true {
		t.Fatalf("status after a 200 challenge: %v", st)
	}
}

// The session keepalive of a scheduled `watch check` reports a renewal block
// that no command saw, because the engine's own scheduler hit it.
func TestWatchKeepaliveReportsAnEngineRenewalBlock(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setBlock("/web/api/auth/refresh", datadomeBlock(t))
	if r := h.run("", "auth", "refresh"); r.code != 5 {
		t.Fatalf("blocked renewal: exit %d\n%s", r.code, r.stderr)
	}
	h.must("", "cooldown", "clear", "--yes")
	h.run("", "watch", "check")
	if cd := decode[map[string]any](t, h.must("", "cooldown").stdout); cd["blocked"] != true {
		t.Fatalf("watch check did not record the engine's renewal block: %v", cd)
	}
	if until := h.pausedUntil(); until == nil {
		t.Fatal("watch check recorded the block but left the engine unpaused")
	}
}

// A running MCP server reports a renewal block the engine hit on its own
// between tool calls.
func TestMCPServerReportsAnEngineRenewalBlock(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setBlock("/web/api/auth/refresh", datadomeBlock(t))
	if r := h.run("", "auth", "refresh"); r.code != 5 {
		t.Fatalf("blocked renewal: exit %d\n%s", r.code, r.stderr)
	}
	h.must("", "cooldown", "clear", "--yes")
	t.Cleanup(cli.UseEngineCheckTick(50 * time.Millisecond))
	s := h.mcpServer()
	deadline := time.Now().Add(30 * time.Second)
	// Only the server runs a command now: read the state files directly.
	for h.throttleState()[h.site()]["blocked_until"] == nil {
		if time.Now().After(deadline) {
			t.Fatal("the mcp server did not record the engine's renewal block")
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.close()
}

// A block seen by a logged-out profile still pauses the running engine,
// which renews another profile's session for the same site.
func TestGuestBlockPausesARunningEngine(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setBlock("/catalog", datadomeBlock(t))
	if r := h.run("", "search", "nike", "--profile", "guest"); r.code != 5 {
		t.Fatalf("blocked guest search: exit %d\n%s", r.code, r.stderr)
	}
	if until := h.pausedUntil(); until == nil {
		t.Fatal("a guest block left the running engine renewing")
	}
}

// chat open checks for a renewal the engine ran on its own and the bot
// protection blocked between polls, and stops with exit 5 on it.
func TestChatOpenReportsAnEngineRenewalBlockBetweenPolls(t *testing.T) {
	h, _ := newSellerHarness(t)
	h.fake.setBlock("/web/api/auth/refresh", datadomeBlock(t))
	if r := h.run("", "auth", "refresh"); r.code != 5 {
		t.Fatalf("blocked renewal: exit %d\n%s", r.code, r.stderr)
	}
	// Forget the cooldown the command recorded and lift the block: the engine
	// still holds the session in its blocked back-off, as after a scheduled
	// renewal, and would keep serving polls with the old credentials.
	h.must("", "cooldown", "clear", "--yes")
	h.fake.setBlock("", nil)
	t.Cleanup(cli.UseChatPoll(20 * time.Millisecond))
	stdin, w := io.Pipe()
	defer w.Close()
	var out, errb bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- cli.Execute("test", []string{"chat", "open", fmt.Sprint(buyerConvID), "--interval", "20ms"}, stdin, &out, &errb)
	}()
	select {
	case code := <-done:
		if code != 5 {
			t.Fatalf("chat open: exit %d\n%s", code, errb.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("chat open kept polling through the engine's blocked renewal")
	}
	if cd := decode[map[string]any](t, h.must("", "cooldown").stdout); cd["blocked"] != true {
		t.Fatalf("chat open did not record the engine's renewal block: %v", cd)
	}
}

// logout writes credentials.toml before the engine deletes the session, so a
// failed write leaves the login usable and a retry works.
func TestLogoutKeepsTheSessionWhenTheFileCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs unix permissions that apply to the test user")
	}
	h := newHarness(t)
	id := decode[map[string]any](t, h.login().stdout)["session_id"].(string)
	dir := filepath.Dir(h.credentialsFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	r := h.run("", "auth", "logout")
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if r.code == 0 {
		t.Fatal("logout succeeded without writing credentials.toml")
	}
	if st := decode[map[string]any](t, h.must("", "auth", "status").stdout); st["session_id"] != id {
		t.Fatalf("status after a failed logout: %v", st)
	}
	h.must("", "me", "show")
	h.must("", "auth", "logout")
	if sessions, err := h.engineClient().List(context.Background()); err != nil || len(sessions) != 0 {
		t.Fatalf("engine sessions after logout: %+v %v", sessions, err)
	}
}

// A session logout dropped from credentials.toml but the engine did not
// delete yet is deleted by the next command that reaches the engine.
func TestPendingSessionDeletionIsRetried(t *testing.T) {
	h := newHarness(t)
	id := decode[map[string]any](t, h.login().stdout)["session_id"].(string)
	if err := os.WriteFile(h.credentialsFile(), []byte("forget_galleton_ids = ['"+id+"']\n[profiles]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.must("", "auth", "logout")
	if sessions, err := h.engineClient().List(context.Background()); err != nil || len(sessions) != 0 {
		t.Fatalf("engine sessions after the retried deletion: %+v %v", sessions, err)
	}
	raw, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), id) {
		t.Fatalf("credentials.toml still queues the deleted session:\n%s", raw)
	}
}

// A terminal engine session must not capture public reads or erase the local
// Profile. Exercise the actual pinned engine, not a replacement SDK mock.
func TestProtocolErrorSessionDoesNotBlockPublicCommands(t *testing.T) {
	h := newHarness(t)
	h.login()
	before := decode[map[string]any](t, h.must("", "auth", "status").stdout)
	h.fake.setBlock("/web/api/auth/refresh", &fakeBlock{status: http.StatusOK, body: []byte(`{}`)})
	if r := h.run("", "auth", "refresh"); r.code != 7 || !strings.Contains(r.stderr, "protocol_error") || !strings.Contains(r.stderr, "missing_set_cookie") {
		t.Fatalf("refresh: exit %d %s", r.code, r.stderr)
	}
	h.fake.setBlock("", nil)
	for _, args := range [][]string{
		{"search", "pixel", "--limit", "1"}, {"category", "list"}, {"brand", "search", "nike"}, {"item", "show", "1000000001"},
	} {
		h.must("", args...)
	}
	status := decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout)
	engine, _ := status["engine"].(map[string]any)
	if status["session_id"] != before["session_id"] || status["session_stored"] != true || status["logged_in"] != false || status["session_valid"] != false || engine["status"] != "protocol_error" || !strings.Contains(fmt.Sprint(status["check_error"]), "protocol_error") {
		t.Fatalf("status: %#v", status)
	}
	r := h.run("", "doctor")
	if r.code != 1 {
		t.Fatalf("doctor: exit%d %s", r.code, r.stderr)
	}
	report := decode[struct {
		Checks []struct {
			Name   string
			OK     bool
			Detail string
		}
	}](t, r.stdout)
	found := false
	for _, check := range report.Checks {
		if check.Name == "site reachable" {
			found = true
			if !check.OK {
				t.Fatalf("guest reachability: %+v", check)
			}
		}
		if check.Name == "session" && check.OK {
			t.Fatal("stale session reported healthy")
		}
	}
	if !found {
		t.Fatal("site check missing")
	}
	if r := h.run("", "me", "show"); r.code != 7 {
		t.Fatalf("account request must not become guest: exit%d %s", r.code, r.stderr)
	}
}

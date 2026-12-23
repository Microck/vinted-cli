package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Microck/galleton/cookiefile"

	"github.com/Microck/vinted-cli/internal/config"
	"github.com/Microck/vinted-cli/internal/galleton"
	"github.com/Microck/vinted-cli/internal/output"
	"github.com/Microck/vinted-cli/internal/throttle"
	"github.com/Microck/vinted-cli/internal/vinted"
)

// managedAccount is the logged-in profile as a vinted.Account. Every request
// carrying the account's cookies goes through the Galleton daemon: it
// attaches the cookies, renews them through Vinted's refresh endpoint, and
// keeps whatever each response sets. After login the CLI never holds a cookie, so two
// processes can never spend the same single-use refresh token.
type managedAccount struct {
	mu       sync.Mutex
	app      *App
	id       string
	provider string
	userID   int64
	checked  bool
}

func (m *managedAccount) client(ctx context.Context) (*galleton.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.app.engineSaved() {
		return nil, &vinted.Error{Kind: vinted.KindAuth, Msg: fmt.Sprintf("the session of profile %q is no longer on this machine. Run `vinted auth login`", m.app.Profile)}
	}
	c, err := m.app.galletonClient(ctx)
	if err != nil {
		return nil, managedError(err)
	}
	if m.checked {
		return c, nil
	}
	meta, err := c.Status(ctx, m.id)
	if err != nil {
		return nil, managedError(err)
	}
	if meta.ID != m.id || meta.Provider != m.provider {
		return nil, &vinted.Error{Kind: vinted.KindAuth, Msg: fmt.Sprintf("the profile's session belongs to another Vinted site (%s, not %s). Run `vinted auth login` for this site", meta.Provider, m.provider)}
	}
	m.checked = true
	if s := m.app.Creds.Profiles[m.app.Profile]; len(s.Replaced) > 0 {
		m.app.dropReplaced(ctx, c, s.Replaced)
	}
	return c, nil
}

func (m *managedAccount) Send(ctx context.Context, method, rawURL string, header http.Header, body []byte) (int, http.Header, []byte, error) {
	c, err := m.client(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	flat := make(map[string]string, len(header))
	for k, v := range header {
		if len(v) > 0 {
			flat[k] = v[0]
		}
	}
	resp, err := c.Request(ctx, m.id, method, rawURL, flat, body)
	if err != nil {
		return 0, nil, nil, m.engineError(ctx, err)
	}
	return resp.Status, resp.Headers, resp.Body, nil
}

func (m *managedAccount) Renew(ctx context.Context) error {
	c, err := m.client(ctx)
	if err != nil {
		return err
	}
	if _, err := c.Refresh(ctx, m.id); err != nil {
		return m.engineError(ctx, err)
	}
	return nil
}

// engineError is managedError for request and renewal failures. When the
// bot protection blocked the engine's own renewal, the CLI starts the same
// shared cooldown (and engine pause) as for a block it saw itself, so no
// process keeps knocking while the site refuses.
func (m *managedAccount) engineError(ctx context.Context, err error) error {
	var apiErr *galleton.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "upstream_blocked" {
		return managedError(err)
	}
	what := "vinted's bot protection (Datadome/Cloudflare) blocked the session engine's token renewal"
	e := &vinted.Error{Kind: vinted.KindBlocked, Status: apiErr.Status, Endpoint: "POST " + vinted.RefreshPath}
	retry := time.Duration(0)
	if !apiErr.RetryAt.IsZero() {
		retry = time.Until(apiErr.RetryAt)
	}
	wait, berr := m.app.Gate.Block(what, retry)
	e.Msg = what + ". Stop running vinted commands: the cli will not contact vinted for the next " + vinted.FormatWait(wait) + ". Open vinted in your normal browser; if it shows a captcha or a block page, solve it there"
	if berr != nil {
		e.Msg += fmt.Sprintf(" (the cooldown could not be saved: %v)", berr)
	}
	if wait > 0 {
		if perr := m.app.pauseSessions(ctx, wait); perr != nil {
			e.Msg += fmt.Sprintf(" (the session engine could not be paused: %v)", perr)
		}
	}
	e.Suggest = vinted.BlockAdvice(m.app.Client.Base, wait)
	return e
}

// pauseSessions pauses the session engine for this site after a block, for
// every profile, whether the engine runs or not and whether this profile is
// logged in or not. The engine is shared, so another program may start it.
func (a *App) pauseSessions(ctx context.Context, d time.Duration) error {
	dir, err := galleton.Dir()
	if err != nil {
		return err
	}
	return galleton.Hold(ctx, dir, vinted.Provider(a.Client.Base), d)
}

// resumeSessions lifts the engine's pause on this site, for every profile.
func (a *App) resumeSessions(ctx context.Context) error {
	dir, err := galleton.Dir()
	if err != nil {
		return err
	}
	if err := galleton.Unpause(ctx, dir, vinted.Provider(a.Client.Base)); err != nil {
		return managedError(err)
	}
	return nil
}

func (m *managedAccount) UserID() int64 { return m.userID }

// status reads the daemon's view of the session without renewing it.
func (m *managedAccount) status(ctx context.Context) (galleton.Metadata, error) {
	c, err := m.client(ctx)
	if err != nil {
		return galleton.Metadata{}, err
	}
	meta, err := c.Status(ctx, m.id)
	if err != nil {
		return meta, managedError(err)
	}
	return meta, nil
}

// managedError maps a daemon failure onto the CLI's error kinds. Nothing is
// replayed automatically: an import, renewal or request may have completed.
func managedError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ve *vinted.Error
	if errors.As(err, &ve) {
		return err
	}
	e := &vinted.Error{Kind: vinted.KindNetwork, Msg: err.Error()}
	var apiErr *galleton.Error
	if !errors.As(err, &apiErr) {
		return e
	}
	e.Status = apiErr.Status
	until := ""
	if !apiErr.RetryAt.IsZero() {
		until = " until " + apiErr.RetryAt.Local().Format("2006-01-02 15:04 MST")
	}
	switch {
	case apiErr.Code == "reauth_required" || apiErr.Code == "renewal_uncertain":
		e.Kind = vinted.KindAuth
		e.Msg = "vinted rejected the stored session or a renewal could not be confirmed. Log in on the website, export the cookies again and run `vinted auth login`"
	case apiErr.Code == "protocol_error":
		e.Kind = vinted.KindAPIChanged
		e.Msg = fmt.Sprintf("the session engine returned HTTP %d (protocol_error): the renewal response did not match its adapter; this is not a confirmed rejected login. Inspect the engine and its adapter before reconnecting", apiErr.Status)
		if apiErr.Diagnostic != "" {
			e.Msg += " [diagnostic: " + apiErr.Diagnostic + "]"
		}
		e.Suggest = []string{"vinted auth service status", "vinted auth status --check"}
	case apiErr.Status == http.StatusNotFound:
		e.Kind = vinted.KindGeneric
		e.Msg = "the session engine returned HTTP 404 (" + apiErr.Code + "): the requested session, provider or endpoint was not found; check the engine configuration and stored session ID"
		e.Suggest = []string{"vinted auth service status", "vinted auth status"}
	case apiErr.Code == "provider_paused":
		e.Kind = vinted.KindBlocked
		e.Msg = "the session engine is paused after a block by vinted's bot protection" + until + "; nothing is sent meanwhile. See `vinted cooldown`"
		e.Suggest = []string{"vinted cooldown"}
	case apiErr.Code == "upstream_blocked" || apiErr.Code == "retry_later" || apiErr.Status == http.StatusTooManyRequests:
		e.Kind = vinted.KindBlocked
		e.Msg = "the session engine is waiting before it contacts vinted again" + until + ". Stop running vinted commands meanwhile"
	case apiErr.Code == "configuration_error":
		e.Kind = vinted.KindAuth
		e.Msg = "the session was imported under a different session engine configuration for this site. Run `vinted auth login` again"
	case apiErr.Code == "provider_conflict":
		e.Kind = vinted.KindUsage
		e.Msg = "the saved session of this site uses a different proxy or site address, so nothing was sent. Run the command with the same VINTED_PROXY or config proxy, or move the session to the current one with `vinted auth refresh --change-proxy`"
		e.Suggest = []string{"vinted auth refresh --change-proxy"}
	case apiErr.Code == "upstream_request_failed":
		e.Msg = "the request reached vinted, or may have, but no answer came back. It was not retried, because it may have taken effect; check before running it again"
	case apiErr.Code == "body_too_large" || apiErr.Code == "response_too_large":
		e.Kind = vinted.KindGeneric
		e.Msg = "the request or vinted's answer exceeds the session engine's size limit"
	case apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden:
		e.Kind = vinted.KindAuth
		e.Msg = "the session engine rejected local access; check its api.token and the site's allowed origins"
	case apiErr.Status < 500:
		e.Kind = vinted.KindGeneric
		e.Msg = "the session engine rejected the request (" + apiErr.Code + ")"
	default:
		e.Msg = "the session engine could not complete the operation (" + apiErr.Code + "); inspect it with `vinted auth service status` before retrying"
	}
	return e
}

// newSessionID names one login's session in the engine all of the user's
// programs share: the provider name, then the credentials file and profile, so
// separate CLI homes never collide and any profile name gives a valid ID, plus
// a random part, so a new login never overwrites the session it replaces.
func (a *App) newSessionID(profile string) (string, error) {
	path, err := filepath.Abs(a.Paths.CredentialsFile)
	if err != nil {
		path = filepath.Clean(a.Paths.CredentialsFile)
	}
	sum := sha256.Sum256([]byte(path + "\x00" + profile))
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("vinted-%x-%x", sum[:20], nonce), nil
}

// privateEngineDir is where vinted-cli 0.5 and older ran an engine of its own.
func (a *App) privateEngineDir() string {
	return filepath.Join(filepath.Dir(a.Paths.CredentialsFile), "galleton")
}

// hasPrivateEngine reports whether its logins still have to move. A daemon the
// user chose with VINTED_GALLETON_DIR never had them.
func (a *App) hasPrivateEngine() bool {
	_, err := os.Stat(a.privateEngineDir())
	return err == nil && !galleton.OwnDir()
}

// engineSaved reports whether a saved session can exist at all. Without an
// engine there is none, and looking for it must not download one.
func (a *App) engineSaved() bool {
	dir, err := galleton.Dir()
	return err == nil && (galleton.Installed(dir) || a.hasPrivateEngine())
}

// engineProxy is the one proxy that everything sent to the site at base goes
// through, "" for a direct connection.
func (a *App) engineProxy(base string) (string, error) {
	if a.proxyErr != nil {
		return "", a.proxyErr
	}
	if a.proxyURL != "" {
		return a.proxyURL, nil
	}
	// Without a configured proxy the guest requests follow HTTPS_PROXY and
	// friends (Go's default transport); the engine ignores its environment, so
	// hand it the proxy they pick, and refuse when NO_PROXY splits the site
	// from its gateway.
	return envProxy(vinted.Origins(base))
}

// engineProvider is what the engine has to know about the site at base: where
// its cookies may go, how to renew them, and its proxy.
func (a *App) engineProvider(base string) (json.RawMessage, error) {
	proxy, err := a.engineProxy(base)
	if err != nil {
		return nil, err
	}
	// A bad request_interval stops every request; the engine's renewals too.
	if err := a.Gate.Err(); err != nil {
		return nil, err
	}
	return vinted.ProviderConfig(base, proxy, a.Gate.Interval(), throttle.Cooldown)
}

// profileSite is the site of a profile.
func (a *App) profileSite(name string) string {
	if d := a.Cfg.Profiles[name].Domain; name != a.Profile && os.Getenv("VINTED_BASE_URL") == "" {
		if d == "" {
			return vinted.DefaultBase
		}
		return "https://" + d
	}
	return a.Client.Base
}

// profileSites are the sites of every profile with a saved session, the
// current one first.
func (a *App) profileSites() []string {
	sites := []string{a.Client.Base}
	for name, s := range a.Creds.Profiles {
		if base := a.profileSite(name); s.GalletonID != "" && !slices.Contains(sites, base) {
			sites = append(sites, base)
		}
	}
	return sites
}

// movableSites adds to sites, which a command is about to use, the ones whose
// logins can move out of the old engine with it. Galleton does not compare
// proxies when it takes sessions over, so that happens here: a login must not
// reach Vinted from another address because the update's first command ran
// without its proxy. A site in sites is refused then, unless the user changes
// the proxy; the login of any other site stays until it is used.
func (a *App) movableSites(sites []string, changeProxy bool) ([]string, error) {
	old := a.privateEngineDir()
	out := slices.Clone(sites)
	for name, s := range a.Creds.Profiles {
		base := a.profileSite(name)
		wanted := slices.Contains(sites, base)
		if wanted && changeProxy || !galleton.HasPrivateSession(old, s.GalletonID) {
			continue
		}
		proxy, err := a.engineProxy(base)
		if err == nil && !galleton.PrivateRoute(old, proxy) {
			err = &vinted.Error{Kind: vinted.KindUsage, Suggest: []string{"vinted auth refresh --change-proxy"},
				Msg: "the previous vinted-cli used this login with a proxy setting that differs from the current one or can no longer be compared, so nothing was sent. Set the VINTED_PROXY or config proxy this login is meant to use, or none for a direct connection, and confirm it once with `vinted auth refresh --change-proxy`"}
		}
		if err != nil && wanted {
			return nil, err
		}
		if err == nil && !slices.Contains(out, base) {
			out = append(out, base)
		}
	}
	return out, nil
}

// galletonClient is this invocation's connection to the session engine.
func (a *App) galletonClient(ctx context.Context) (*galleton.Client, error) {
	if a.sessionClient != nil {
		return a.sessionClient, nil
	}
	c, err := a.openEngine(ctx, []string{a.Client.Base}, a.changeProxy)
	if err != nil {
		return nil, err
	}
	a.dropPending(ctx, c)
	a.sessionClient = c
	return c, nil
}

// openEngine connects to the engine, which it installs and starts if needed,
// and registers the providers of sites. Every running cooldown is a saved pause
// before the engine can start, because it renews due sessions at once. That
// happens under the cooldown lock: a block that another process records is
// either seen here, or recorded (and paused) after the engine is up.
func (a *App) openEngine(ctx context.Context, sites []string, changeProxy bool) (*galleton.Client, error) {
	dir, err := galleton.Dir()
	if err != nil {
		return nil, err
	}
	moving := a.hasPrivateEngine()
	if moving {
		if sites, err = a.movableSites(sites, changeProxy); err != nil {
			return nil, err
		}
	}
	var providers []json.RawMessage
	for _, base := range sites {
		p, err := a.engineProvider(base)
		if err != nil {
			return nil, err
		}
		providers = append(providers, p)
	}
	var c *galleton.Client
	open := func() (err error) {
		c, err = galleton.Open(ctx, dir, providers, changeProxy)
		return err
	}
	hold := func(blocked map[string]time.Time) error {
		for provider, d := range a.pausesFor(blocked) {
			if err := galleton.Hold(ctx, dir, provider, d); err != nil {
				return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", provider, err)
			}
		}
		return nil
	}
	fresh := !galleton.Installed(dir)
	if fresh {
		// Nothing is saved there that could renew, and the download must not
		// keep other commands waiting for the lock.
		if err := open(); err != nil {
			return nil, err
		}
	}
	err = a.Gate.HoldCooldowns(ctx, func(blocked map[string]time.Time) error {
		if !fresh {
			if err := hold(blocked); err != nil {
				return err
			}
			if err := open(); err != nil {
				return err
			}
		}
		// Again for a site that was only registered now: its pause must be
		// there before its first session is.
		return hold(blocked)
	})
	if err != nil {
		return nil, err
	}
	if moving {
		if err := a.movePrivateEngine(ctx, c, dir); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// movePrivateEngine brings the logins of vinted-cli 0.5 and older into the
// shared engine. See galleton.AdoptPrivate, which says when to remove this.
func (a *App) movePrivateEngine(ctx context.Context, c *galleton.Client, dir string) error {
	old := a.privateEngineDir()
	// First its service, or that starts the old engine again.
	serr := retireOldService(ctx, old, func() error { return galleton.InstallService(ctx, dir) })
	if serr != nil {
		fmt.Fprintf(a.Stderr, "vinted: background renewal could not be moved to the shared session engine yet (%v). The next command tries again; `vinted auth service disable` turns it off\n", serr)
	}
	// From the file and under its lock, not from a.Creds: another command may have
	// saved a login since this one started, for example during the download.
	used := func() (ids []string, unlock func(), err error) {
		if unlock, err = config.LockCredentials(ctx, a.Paths.CredentialsFile); err != nil {
			return nil, nil, err
		}
		creds, err := config.LoadCredentials(a.Paths.CredentialsFile)
		if err != nil {
			unlock()
			return nil, nil, err
		}
		for _, s := range creds.Profiles {
			ids = append(ids, s.GalletonID)
		}
		return ids, unlock, nil
	}
	kept, err := galleton.AdoptPrivate(ctx, c, old, used)
	if err == nil && len(kept) == 0 && serr == nil {
		err = os.RemoveAll(old)
	}
	if err != nil {
		return fmt.Errorf("the saved login could not be moved to the shared session engine. It is still in %s, and the next command tries again: %w", old, err)
	}
	if len(kept) > 0 {
		fmt.Fprintf(a.Stderr, "vinted: these saved logins could not move to the shared session engine yet and stay in %s: %s. Use their profile, or run `vinted auth login` for it\n", old, strings.Join(kept, ", "))
	}
	return nil
}

// pausesFor maps running cooldowns by host to engine provider pauses. Every
// site's cooldown counts, not only this profile's: the engine renews the
// sessions of all profiles.
func (a *App) pausesFor(blocked map[string]time.Time) map[string]time.Duration {
	current := ""
	if u, err := url.Parse(a.Client.Base); err == nil {
		current = u.Host
	}
	pauses := map[string]time.Duration{}
	for host, until := range blocked {
		base := "https://" + host
		if host == current {
			base = a.Client.Base
		}
		provider := vinted.Provider(base)
		// Every custom host maps to one provider name, but the engine is set up
		// for this profile's custom site only: another one's cooldown is not ours.
		if provider == "vinted-custom" && host != current {
			continue
		}
		if d := time.Until(until); d > pauses[provider] {
			pauses[provider] = d
		}
	}
	return pauses
}

// dropProfileSession removes a profile from credentials.toml and then deletes
// its engine sessions. The file is written first, with the session ids moved
// to the pending list, so a failed write leaves everything as it was and the
// file never names a session the engine already deleted. A deletion that
// fails stays pending: the next command that reaches the engine retries it.
// It does not log the browser out.
func (a *App) dropProfileSession(ctx context.Context, profile string) error {
	if s, ok := a.Creds.Profiles[profile]; ok {
		for _, id := range append(append([]string{}, s.Replaced...), s.GalletonID) {
			if id != "" && !slices.Contains(a.Creds.Forget, id) {
				a.Creds.Forget = append(a.Creds.Forget, id)
			}
		}
		delete(a.Creds.Profiles, profile)
		if err := a.saveCreds(); err != nil {
			return err
		}
	}
	if len(a.Creds.Forget) == 0 {
		return nil
	}
	if !a.engineSaved() {
		a.Creds.Forget = nil // They went with the engine that held them.
		return a.saveCreds()
	}
	c, err := a.galletonClient(ctx)
	if err != nil {
		return fmt.Errorf("the profile is logged out here, but its session is still in the session engine and is deleted by the next command that reaches it: %w", managedError(err))
	}
	a.dropPending(ctx, c)
	if n := len(a.Creds.Forget); n > 0 {
		return fmt.Errorf("the profile is logged out here, but the session engine could not delete %d session(s) yet; the next command that reaches it retries", n)
	}
	return nil
}

// dropPending deletes the engine sessions logout and profile remove left
// pending, and records the ones that still could not be deleted. Failure is
// a warning: they are retried on the next attach.
func (a *App) dropPending(ctx context.Context, c *galleton.Client) {
	if len(a.Creds.Forget) == 0 {
		return
	}
	var left []string
	for _, id := range a.Creds.Forget {
		if err := c.Forget(ctx, id); err != nil {
			fmt.Fprintf(a.Stderr, "vinted: could not remove the logged-out session %s from the engine yet (it is retried later): %v\n", id, managedError(err))
			left = append(left, id)
		}
	}
	if len(left) == len(a.Creds.Forget) {
		return
	}
	a.Creds.Forget = left
	if err := a.saveCreds(); err != nil {
		fmt.Fprintf(a.Stderr, "vinted: could not record the logged-out sessions left to remove: %v\n", err)
	}
}

// dropReplaced deletes engine sessions a login replaced, and records in
// credentials.toml the ones that still could not be deleted.
func (a *App) dropReplaced(ctx context.Context, c *galleton.Client, ids []string) {
	var left []string
	for _, id := range ids {
		if err := c.Forget(ctx, id); err != nil {
			fmt.Fprintf(a.Stderr, "vinted: could not remove the replaced session %s from the engine yet (it is retried later): %v\n", id, managedError(err))
			left = append(left, id)
		}
	}
	s, ok := a.Creds.Profiles[a.Profile]
	if !ok || slices.Equal(s.Replaced, left) {
		return
	}
	s.Replaced = left
	a.Creds.Profiles[a.Profile] = s
	if err := a.saveCreds(); err != nil {
		fmt.Fprintf(a.Stderr, "vinted: could not record the sessions left to remove: %v\n", err)
	}
}

// envProxy is the proxy the standard environment variables pick for origins,
// empty for a direct connection. Every origin must get the same answer.
func envProxy(origins []string) (string, error) {
	choice := ""
	for i, o := range origins {
		u, err := url.Parse(o)
		if err != nil {
			return "", err
		}
		p, err := http.ProxyFromEnvironment(&http.Request{URL: u})
		if err != nil {
			return "", output.Usagef("HTTPS_PROXY/HTTP_PROXY: %v", err)
		}
		got := ""
		if p != nil {
			got = p.String()
		}
		if i > 0 && got != choice {
			return "", output.Usagef("NO_PROXY sends %s and %s different ways, but the session engine has one route per Vinted site. Set VINTED_PROXY, or make NO_PROXY cover both hosts or none", origins[0], o)
		}
		choice = got
	}
	return choice, nil
}

// managedLogin imports an export into the daemon under a new session ID,
// validates it by reading the account through the daemon, and only then
// points the profile at it and deletes the session it replaces. A login that
// fails leaves the previous session as it was.
func (a *App) managedLogin(ctx context.Context, export vinted.CookieExport, domain string) error {
	base := a.Client.Base
	cookies := export.For(base)
	// The export passes through this process once; keep its secrets out of
	// --debug output and error bodies (short values are flags, not secrets).
	for _, c := range export.Cookies {
		if len(c.Value) >= 16 {
			a.Client.Redact(c.Value)
		}
	}
	if !hasCookie(cookies, vinted.RefreshCookie) {
		return output.Usagef("the export has no %s for %s; export the cookies of a logged-in tab of that site, or pass --domain", vinted.RefreshCookie, siteHostname(base))
	}
	provider := vinted.Provider(base)
	id, err := a.newSessionID(a.Profile)
	if err != nil {
		return err
	}
	previous := a.Creds.Profiles[a.Profile].GalletonID
	pending := append([]string{}, a.Creds.Profiles[a.Profile].Replaced...)
	// Logging in through another proxy than before is how the user changes it.
	a.changeProxy = true
	c, err := a.galletonClient(ctx)
	if err != nil {
		return managedError(err)
	}
	in := galleton.Credentials{Provider: provider, CookieOrigin: base, Cookies: cookies}
	// The expiry of this site's own access token: an export can carry
	// another site's login too.
	if exp := vinted.AccessExpiry(cookies); !exp.IsZero() {
		exp = exp.UTC()
		in.AccessExpiresAt = &exp
	}
	// The daemon renews an imported session right away. That renewal is a
	// request to Vinted like any other, so it waits for the gate (and a
	// cooldown refuses the login) before the import that triggers it.
	if err := a.Gate.Wait(ctx); err != nil {
		return err
	}
	forget := func(id, what string) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		err := c.Forget(cleanup, id)
		if err == nil {
			return
		}
		// Queue it with the profile's replaced sessions, which the next
		// command that reaches the engine deletes. A profile without a
		// session yet has nothing to hang it on: the warning names it.
		if s, ok := a.Creds.Profiles[a.Profile]; ok && s.GalletonID != "" && s.GalletonID != id && !slices.Contains(s.Replaced, id) {
			s.Replaced = append(s.Replaced, id)
			a.Creds.Profiles[a.Profile] = s
			if serr := a.saveCreds(); serr == nil {
				fmt.Fprintf(a.Stderr, "vinted: could not remove the %s session %s from the engine yet (it is retried later): %v\n", what, id, managedError(err))
				return
			}
			s.Replaced = s.Replaced[:len(s.Replaced)-1]
			a.Creds.Profiles[a.Profile] = s
		}
		fmt.Fprintf(a.Stderr, "vinted: could not remove the %s session %s from the engine: %v\n", what, id, managedError(err))
	}
	// The token's lifetime runs from its JWT iat, else from before the
	// import, so the renewal the engine makes right after it moves its
	// expiry (noteRenewal) by a whole lifetime.
	issued, refreshExpires := vinted.RefreshLifetime(cookies)
	if issued.IsZero() || !issued.Before(refreshExpires) {
		issued = time.Now()
	}
	if _, err := c.Connect(ctx, id, in); err != nil {
		// A lost answer or a cancel may hide a completed import: remove the
		// new session either way (forgetting a missing one is a no-op).
		forget(id, "unconfirmed")
		return managedError(err)
	}
	a.Account = &managedAccount{app: a, id: id, provider: provider, checked: true}
	a.Client.Account = a.Account
	me, err := a.Client.Me(ctx)
	if err != nil {
		forget(id, "rejected")
		return err
	}
	if export.BrowserUserID != 0 && me.ID != export.BrowserUserID {
		forget(id, "mismatched")
		return errors.New("the session engine returned a different account than the browser; the profile was not changed")
	}
	a.Account.userID = me.ID
	// The profile's site goes to config.toml first: a session for one site
	// must never be recorded next to another site's domain. Each step that
	// fails undoes the ones before it and keeps the previous session.
	oldDefault := a.Cfg.DefaultProfile
	oldProfile, hadProfile := a.Cfg.Profiles[a.Profile]
	// First profile becomes the default; the site sticks to the profile.
	if a.Cfg.DefaultProfile == "" {
		a.Cfg.DefaultProfile = a.Profile
	}
	if a.Cfg.Profiles == nil {
		a.Cfg.Profiles = map[string]config.ProfileConfig{}
	}
	if domain != "" {
		p := a.Cfg.Profiles[a.Profile]
		p.Domain = domain
		a.Cfg.Profiles[a.Profile] = p
	}
	if err := a.saveConfig(); err != nil {
		forget(id, "new")
		return fmt.Errorf("config.toml could not be saved, so the profile keeps its previous session: %w", err)
	}
	// The sessions this login replaces are recorded in the same write, so a
	// crash before they are deleted still leaves them reachable for cleanup.
	if previous != "" && previous != id {
		pending = append(pending, previous)
	}
	oldSession, hadSession := a.Creds.Profiles[a.Profile]
	now := time.Now().UTC()
	a.Creds.Profiles[a.Profile] = config.Session{GalletonID: id, Replaced: pending, UserID: me.ID, Login: me.Login, UpdatedAt: now, RefreshIssued: issued.UTC(), RefreshExpires: refreshExpires.UTC()}
	if err := a.saveCreds(); err != nil {
		// The profile keeps its previous session, in memory too.
		if hadSession {
			a.Creds.Profiles[a.Profile] = oldSession
		} else {
			delete(a.Creds.Profiles, a.Profile)
		}
		a.Cfg.DefaultProfile = oldDefault
		if hadProfile {
			a.Cfg.Profiles[a.Profile] = oldProfile
		} else {
			delete(a.Cfg.Profiles, a.Profile)
		}
		if cerr := a.saveConfig(); cerr != nil {
			fmt.Fprintf(a.Stderr, "vinted: could not restore config.toml: %v\n", cerr)
		}
		forget(id, "new")
		return fmt.Errorf("credentials.toml could not be saved, so the profile keeps its previous session: %w", err)
	}
	// Delete the replaced session (and any left from earlier logins). One
	// that cannot be deleted now stays recorded and is retried later, so no
	// unreferenced credential is left renewing in the vault.
	a.dropReplaced(ctx, c, pending)
	return nil
}

func hasCookie(list []cookiefile.Cookie, name string) bool {
	for _, c := range list {
		if c.Name == name && c.Value != "" {
			return true
		}
	}
	return false
}

// siteHostname is a base URL's host name, without port.
func siteHostname(base string) string {
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return base
}

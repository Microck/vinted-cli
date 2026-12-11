package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/Microck/galleton/cookiefile"
	"github.com/Microck/vinted-cli/internal/vinted"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// browserLogin creates a dedicated browser session. Its refresh token is only
// handed to the session engine after the browser has stopped using it.
func browserLogin(ctx context.Context, base string) (vinted.CookieExport, error) {
	opts, err := browserAllocatorOptions()
	if err != nil {
		return vinted.CookieExport{}, err
	}
	allocator, stopAllocator := chromedp.NewExecAllocator(ctx, opts...)
	defer stopAllocator()
	browser, stopBrowser := chromedp.NewContext(allocator)
	defer stopBrowser()
	if err := chromedp.Run(browser); err != nil {
		return vinted.CookieExport{}, errors.New("could not open a supported browser; install Chrome or Chromium and ensure a graphical desktop is available")
	}
	if err := chromedp.Run(browser, chromedp.Navigate(base)); err != nil {
		return vinted.CookieExport{}, errors.New("the browser started but could not open the Vinted site; check the connection and try again")
	}
	return captureBrowserSession(browser, base, func() error {
		closeCtx, cancel := context.WithTimeout(browser, 10*time.Second)
		defer cancel()
		return chromedp.Cancel(closeCtx)
	})
}

func captureBrowserSession(browser context.Context, base string, closeBrowser func() error) (vinted.CookieExport, error) {
	deadline, cancel := context.WithTimeout(browser, 5*time.Minute)
	defer cancel()
	state := browserLoginDiagnostic{identity: "not checked"}
	var browserUserID int64
	export, err := collectBrowserSession(deadline, base, func(ctx context.Context) ([]*network.Cookie, error) {
		var cookies []*network.Cookie
		err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
			var err error
			cookies, err = network.GetCookies().WithURLs([]string{base + "/", base + "/web/api/auth/refresh", base + "/api/v2/"}).Do(ctx)
			return err
		}))
		if err == nil {
			filtered := browserCookies(cookies, base)
			state.access = hasCookie(filtered.Cookies, vinted.AccessCookie)
			state.refresh = hasCookie(filtered.Cookies, vinted.RefreshCookie)
		}
		return cookies, err
	}, func(ctx context.Context) (bool, error) {
		id, err := browserMenuAccount(ctx, base)
		if err != nil {
			state.identity = "browser check failed"
			return false, err
		}
		if id == 0 {
			state.identity = "account menu not identified"
			return false, nil
		}
		state.identity = "account menu found; engine verification pending"
		browserUserID = id
		return true, nil
	}, closeBrowser)
	if err != nil && errors.Is(deadline.Err(), context.DeadlineExceeded) {
		return vinted.CookieExport{}, fmt.Errorf("browser login timed out (access cookie present: %t; refresh cookie present: %t; identity: %s); no session was imported", state.access, state.refresh, state.identity)
	}
	if err == nil {
		export.BrowserUserID = browserUserID
	}
	return export, err
}

// browserResume reconnects to an isolated browser started by this prototype.
// It opens a separate tab so failure cannot close the user's existing tab.
func browserResume(ctx context.Context, base, address string) (vinted.CookieExport, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return vinted.CookieExport{}, errors.New("browser endpoint must be a loopback IPv4 address and port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return vinted.CookieExport{}, errors.New("invalid browser debugging port")
	}
	allocator, stopAllocator := chromedp.NewRemoteAllocator(ctx, "http://"+address)
	defer stopAllocator()
	root, stopRoot := chromedp.NewContext(allocator)
	defer stopRoot()
	targets, err := chromedp.Targets(root)
	if err != nil {
		return vinted.CookieExport{}, errors.New("could not connect to the isolated browser")
	}
	pages := 0
	var browserContextID cdp.BrowserContextID
	for _, target := range targets {
		if target.Type != "page" || strings.HasPrefix(target.URL, "devtools://") {
			continue
		}
		pages++
		browserContextID = target.BrowserContextID
		if !(target.URL == base || strings.HasPrefix(target.URL, base+"/")) {
			return vinted.CookieExport{}, errors.New("browser contains an unexpected tab or profile; no session was imported")
		}
	}
	if pages != 1 {
		return vinted.CookieExport{}, errors.New("browser must contain exactly one Vinted tab; no session was imported")
	}
	tab, stopTab := chromedp.NewContext(root)
	defer stopTab()
	if err := chromedp.Run(tab, chromedp.Navigate(base)); err != nil {
		return vinted.CookieExport{}, errors.New("could not open a Vinted tab in the isolated browser")
	}
	newTargets, err := chromedp.Targets(root)
	if err != nil {
		return vinted.CookieExport{}, errors.New("could not verify the browser profile")
	}
	matched := false
	for _, info := range newTargets {
		if info.TargetID == chromedp.FromContext(tab).Target.TargetID && info.BrowserContextID == browserContextID {
			matched = true
		}
	}
	if !matched {
		return vinted.CookieExport{}, errors.New("browser tab is in a different profile; no session was imported")
	}
	return captureBrowserSession(tab, base, func() error {
		closeCtx, cancel := context.WithTimeout(root, 10*time.Second)
		defer cancel()
		browserContext := chromedp.FromContext(root).Browser
		// Chrome may close the transport before acknowledging Browser.close.
		// Require both a lost connection and a closed debugging port instead.
		closeResult := make(chan error, 1)
		go func() {
			closeResult <- browser.Close().Do(cdp.WithExecutor(closeCtx, chromedp.FromContext(tab).Target))
		}()
		select {
		case <-browserContext.LostConnection:
		case err := <-closeResult:
			if err != nil {
				return fmt.Errorf("browser close request: %w", err)
			}
			select {
			case <-browserContext.LostConnection:
			case <-closeCtx.Done():
				return closeCtx.Err()
			}
		case <-closeCtx.Done():
			return closeCtx.Err()
		}
		for {
			conn, err := net.DialTimeout("tcp4", address, 200*time.Millisecond)
			if err != nil {
				return nil
			}
			conn.Close()
			select {
			case <-closeCtx.Done():
				return closeCtx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
}

// browserMenuAccount reads only the current page; Galleton still verifies the
// imported session with the provider before the profile is saved.
func browserMenuAccount(ctx context.Context, base string) (int64, error) {
	var result string
	check := fmt.Sprintf(`(async () => {
		if (location.origin !== %q) return "";
		const inbox = document.querySelector('a[href="/inbox"]');
		if (!inbox || !document.querySelector('a[href="/member/items/favourite_list"]')) return "";
		let menu = document.querySelector('[class$="_user-menu-groups"]');
		if (!menu) {
			const parent = inbox.parentElement?.parentElement?.parentElement;
			const buttons = parent ? [...parent.querySelectorAll('button')].filter(b => b.querySelector('img')) : [];
			if (buttons.length !== 1) return "";
			buttons[0].click();
			await new Promise(resolve => setTimeout(resolve, 200));
			menu = document.querySelector('[class$="_user-menu-groups"]');
		}
		if (!menu) return "";
		const ids = [...menu.querySelectorAll('a[href^="/member/"]')]
			.map(a => a.getAttribute('href'))
			.filter(href => /^\/member\/[1-9][0-9]*$/.test(href))
			.map(href => href.slice(8));
		return ids.length === 1 ? ids[0] : "";
	})()`, base)
	err := chromedp.Run(ctx, chromedp.Evaluate(check, &result, chromedp.EvalAsValue, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }))
	if err != nil {
		return 0, errors.New("could not inspect the browser account menu")
	}
	if result == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(result, 10, 64)
	if err != nil || id <= 0 {
		return 0, nil
	}
	return id, nil
}

type browserLoginDiagnostic struct {
	access, refresh bool
	identity        string
}

func browserAllocatorOptions() ([]chromedp.ExecAllocatorOption, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("could not reserve a local browser debugging port")
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return nil, errors.New("could not release the local browser debugging port")
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.Flag("headless", false),
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("remote-debugging-address", "127.0.0.1"),
		chromedp.Flag("remote-debugging-port", strconv.Itoa(port)))
	return opts, nil
}

// collectBrowserSession returns cookies only after the browser has closed.
func collectBrowserSession(ctx context.Context, base string, read func(context.Context) ([]*network.Cookie, error), verify func(context.Context) (bool, error), closeBrowser func() error) (vinted.CookieExport, error) {
	var lastAttempt [32]byte
	var attempted bool
	var lastCheck time.Time
	for {
		if ctx.Err() != nil {
			return vinted.CookieExport{}, errors.New("browser login timed out or was cancelled")
		}
		cookies, err := read(ctx)
		if err != nil {
			return vinted.CookieExport{}, errors.New("browser login did not complete; the browser was closed or the login timed out")
		}
		if ctx.Err() != nil {
			return vinted.CookieExport{}, errors.New("browser login timed out or was cancelled")
		}
		export := browserCookies(cookies, base)
		if hasCookie(export.Cookies, vinted.RefreshCookie) && hasCookie(export.Cookies, vinted.AccessCookie) {
			candidate := sessionFingerprint(export.Cookies)
			if !attempted || candidate != lastAttempt || time.Since(lastCheck) >= 30*time.Second {
				valid, err := verify(ctx)
				attempted, lastAttempt, lastCheck = true, candidate, time.Now()
				if err == nil {
					if valid {
						// Re-read after the account check to avoid handing over a
						// token rotated by the browser during the request.
						latest, err := read(ctx)
						if err != nil || ctx.Err() != nil {
							return vinted.CookieExport{}, errors.New("browser login did not complete")
						}
						latestExport := browserCookies(latest, base)
						if sessionFingerprint(latestExport.Cookies) != candidate {
							continue
						}
						export = latestExport
						if err := closeBrowser(); err != nil {
							return vinted.CookieExport{}, errors.New("could not close the temporary browser; the session was not imported")
						}
						return export, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return vinted.CookieExport{}, errors.New("browser login timed out before a Vinted session appeared")
		case <-time.After(time.Second):
		}
	}
}

// sessionFingerprint is used only in memory to avoid repeating account checks.
func sessionFingerprint(cookies []cookiefile.Cookie) [32]byte {
	h := sha256.New()
	for _, c := range cookies {
		if c.Name == vinted.RefreshCookie || c.Name == vinted.AccessCookie {
			h.Write([]byte(c.Name))
			h.Write([]byte{0})
			h.Write([]byte(c.Value))
			h.Write([]byte{0})
		}
	}
	var result [32]byte
	copy(result[:], h.Sum(nil))
	return result
}

// browserCookies retains only unpartitioned cookies applicable to the chosen
// Vinted host. Third-party sign-in cookies never enter the session engine.
func browserCookies(cookies []*network.Cookie, base string) vinted.CookieExport {
	host := siteHostname(base)
	out := vinted.CookieExport{Site: host, Sites: []string{host}}
	for _, c := range cookies {
		if c == nil || c.PartitionKey != nil || c.PartitionKeyOpaque || c.Name == "" {
			continue
		}
		domain := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if domain == "" || (domain != host && !strings.HasSuffix(host, "."+domain)) {
			continue
		}
		cookie := cookiefile.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain,
			HostOnly: !strings.HasPrefix(c.Domain, "."), Path: c.Path, Secure: c.Secure,
			HTTPOnly: c.HTTPOnly, SameSite: strings.ToLower(string(c.SameSite))}
		if !c.Session && c.Expires > 0 {
			expires := time.Unix(int64(c.Expires), 0)
			cookie.Expires = &expires
		}
		out.Cookies = append(out.Cookies, cookie)
	}
	return out
}

func browserSite(domain, current string) (string, error) {
	if domain == "" {
		domain = siteHostname(current)
	}
	domain = vinted.NormalizeSite(domain)
	base := "https://" + domain
	if !strings.HasPrefix(domain, "www.vinted.") || vinted.Provider(base) == "vinted-custom" || siteHostname(base) != domain {
		return "", fmt.Errorf("browser login requires a supported Vinted site, such as www.vinted.it")
	}
	return base, nil
}

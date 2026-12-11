package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Microck/vinted-cli/internal/vinted"
	"github.com/chromedp/cdproto/network"
)

// BrowserImportForTest invokes the real managed import with a synthetic browser identity.
func BrowserImportForTest(cookiePath string, browserID int64) error {
	a := &App{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard}
	root := a.rootCmd()
	if err := a.setup(root); err != nil {
		return err
	}
	defer func() {
		if a.sessionClient != nil {
			a.sessionClient.Close()
		}
	}()
	f, err := os.Open(cookiePath)
	if err != nil {
		return err
	}
	defer f.Close()
	export, err := vinted.ReadCookieExport(f, siteHostname(a.Client.Base))
	if err != nil {
		return err
	}
	export.BrowserUserID = browserID
	return a.managedLogin(context.Background(), export, "")
}

func TestBrowserSite(t *testing.T) {
	for _, tc := range []struct {
		domain, current, want string
		valid                 bool
	}{
		{"vinted.it", "https://www.vinted.fr", "https://www.vinted.it", true},
		{"", "https://www.vinted.fr", "https://www.vinted.fr", true},
		{"www.vinted.it.evil.example", "", "", false},
		{"www.vinted.it@evil.example", "", "", false},
		{"localhost:8080", "", "", false},
	} {
		got, err := browserSite(tc.domain, tc.current)
		if (err == nil) != tc.valid || got != tc.want {
			t.Errorf("browserSite(%q, %q) = %q, %v", tc.domain, tc.current, got, err)
		}
	}
}

func TestBrowserCookiesFiltersOriginsAndPreservesAttributes(t *testing.T) {
	cookies := []*network.Cookie{
		{Name: "refresh_token_web", Value: "synthetic-refresh", Domain: ".vinted.it", Path: "/web", Secure: true, HTTPOnly: true, Expires: 1800000000},
		{Name: "access_token_web", Value: "synthetic-access", Domain: "www.vinted.it", Path: "/", Session: true},
		{Name: "other", Value: "third-party", Domain: "accounts.example.com", Path: "/"},
		{Name: "wrong-site", Value: "wrong", Domain: ".vinted.fr", Path: "/"},
		{Name: "partitioned", Value: "wrong", Domain: ".vinted.it", Path: "/", PartitionKeyOpaque: true},
	}
	got := browserCookies(cookies, "https://www.vinted.it")
	if len(got.Cookies) != 2 || got.Site != "www.vinted.it" {
		t.Fatalf("unexpected result: site %q, %d cookies", got.Site, len(got.Cookies))
	}
	first := got.Cookies[0]
	if first.HostOnly || !first.HTTPOnly || !first.Secure || first.Path != "/web" || first.Expires == nil || first.Expires.Unix() != 1800000000 {
		t.Fatal("cookie scope or attributes were not preserved")
	}
	if !got.Cookies[1].HostOnly || got.Cookies[1].Expires != nil {
		t.Fatal("host-only or session cookie was not preserved")
	}
}

func TestBrowserSessionRequiresClosureBeforeHandoff(t *testing.T) {
	cookies := []*network.Cookie{
		{Name: "refresh_token_web", Value: "synthetic-refresh", Domain: ".vinted.it", Path: "/"},
		{Name: "access_token_web", Value: "synthetic-access", Domain: ".vinted.it", Path: "/"},
	}
	closed := false
	read := func(context.Context) ([]*network.Cookie, error) { return cookies, nil }
	got, err := collectBrowserSession(context.Background(), "https://www.vinted.it", read, func(context.Context) (bool, error) { return true, nil }, func() error { closed = true; return nil })
	if err != nil || !closed || len(got.Cookies) != 2 {
		t.Fatalf("session not handed off after closure: %v", err)
	}
	got, err = collectBrowserSession(context.Background(), "https://www.vinted.it", read, func(context.Context) (bool, error) { return true, nil }, func() error { return errors.New("synthetic secret") })
	if err == nil || len(got.Cookies) != 0 || strings.Contains(err.Error(), "synthetic secret") {
		t.Fatal("failed closure exposed or returned the session")
	}
}

func TestBrowserSessionCancellationDoesNotReturnCookies(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := collectBrowserSession(ctx, "https://www.vinted.it", func(context.Context) ([]*network.Cookie, error) { return nil, nil }, func(context.Context) (bool, error) { return false, nil }, func() error { t.Fatal("closed a session without cookies"); return nil })
	if err == nil || len(got.Cookies) != 0 {
		t.Fatal("cancelled login returned a session")
	}
}

func TestBrowserSessionWaitsForVerifiedAccount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	guest := []*network.Cookie{
		{Name: "refresh_token_web", Value: "guest-refresh", Domain: ".vinted.it", Path: "/"},
		{Name: "access_token_web", Value: "guest-access", Domain: ".vinted.it", Path: "/"},
	}
	member := []*network.Cookie{
		{Name: "refresh_token_web", Value: "member-refresh", Domain: ".vinted.it", Path: "/"},
		{Name: "access_token_web", Value: "member-access", Domain: ".vinted.it", Path: "/"},
	}
	reads, checks := 0, 0
	closed := false
	result, err := collectBrowserSession(ctx, "https://www.vinted.it", func(context.Context) ([]*network.Cookie, error) {
		reads++
		if reads < 2 {
			return guest, nil
		}
		return member, nil
	}, func(context.Context) (bool, error) {
		checks++
		if checks == 1 {
			return false, nil
		}
		return true, nil
	}, func() error { closed = true; return nil })
	if err != nil || checks != 2 || !closed || len(result.Cookies) != 2 || result.Cookies[0].Value != "member-refresh" {
		t.Fatalf("guest session was not rejected before member login: checks=%d closed=%v err=%v", checks, closed, err)
	}
}

func TestBrowserSessionDoesNotCloseForGuestCookies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	guest := []*network.Cookie{
		{Name: "refresh_token_web", Value: "guest-refresh", Domain: ".vinted.it", Path: "/"},
		{Name: "access_token_web", Value: "guest-access", Domain: ".vinted.it", Path: "/"},
	}
	checks := 0
	result, err := collectBrowserSession(ctx, "https://www.vinted.it", func(context.Context) ([]*network.Cookie, error) {
		return guest, nil
	}, func(context.Context) (bool, error) {
		checks++
		return false, nil
	}, func() error { t.Fatal("browser closed before an account was verified"); return nil })
	if err == nil || len(result.Cookies) != 0 || checks != 1 {
		t.Fatalf("guest login: checks=%d cookies=%d err=%v", checks, len(result.Cookies), err)
	}
}

func TestBrowserSessionDoesNotRepeatFailedIdentityCheck(t *testing.T) {
	cookies := []*network.Cookie{
		{Name: "refresh_token_web", Value: "synthetic-refresh", Domain: ".vinted.it", Path: "/"},
		{Name: "access_token_web", Value: "synthetic-access", Domain: ".vinted.it", Path: "/"},
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"check error", errors.New("synthetic secret")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			checks := 0
			result, err := collectBrowserSession(ctx, "https://www.vinted.it", func(context.Context) ([]*network.Cookie, error) {
				return cookies, nil
			}, func(context.Context) (bool, error) {
				checks++
				return false, tc.err
			}, func() error { t.Fatal("browser closed after failed check"); return nil })
			if err == nil || checks != 1 || len(result.Cookies) != 0 || strings.Contains(err.Error(), "synthetic secret") {
				t.Fatalf("checks=%d, error=%v", checks, err)
			}
		})
	}
}

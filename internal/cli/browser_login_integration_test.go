package cli

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microck/vinted-cli/internal/vinted"
	"github.com/chromedp/chromedp"
)

func TestBrowserConfigurationLocal(t *testing.T) {
	if os.Getenv("VINTED_TEST_BROWSER") != "1" {
		t.Skip("set VINTED_TEST_BROWSER=1 to test with a graphical Chrome or Chromium")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><button id="test" onclick="this.textContent='clicked'">click</button></body></html>`))
	}))
	defer server.Close()
	opts, err := browserAllocatorOptions()
	if err != nil {
		t.Fatal(err)
	}
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAllocator()
	browser, cancelBrowser := chromedp.NewContext(allocator)
	defer cancelBrowser()
	ctx, cancel := context.WithTimeout(browser, 30*time.Second)
	defer cancel()
	var webdriver bool
	var clicked bool
	if err := chromedp.Run(ctx, chromedp.Navigate(server.URL), chromedp.Evaluate(`navigator.webdriver`, &webdriver)); err != nil {
		t.Fatalf("navigate and inspect: %v", err)
	}
	if err := chromedp.Run(ctx, chromedp.Click(`test`, chromedp.ByID), chromedp.Poll(`document.getElementById('test').textContent === 'clicked'`, &clicked)); err != nil {
		t.Fatalf("click and read: %v", err)
	}
	if webdriver || !clicked {
		t.Fatalf("webdriver=%v, clicked=%v", webdriver, clicked)
	}
}

func TestBrowserLoginReportsNavigationFailure(t *testing.T) {
	if os.Getenv("VINTED_TEST_BROWSER") != "1" {
		t.Skip("set VINTED_TEST_BROWSER=1 to test with a graphical Chrome or Chromium")
	}
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := browserLogin(ctx, address)
	if err == nil || !strings.Contains(err.Error(), "browser started but could not open") {
		t.Fatalf("expected a navigation error after browser startup, got %v", err)
	}
}

func TestBrowserResumeLocalBrowser(t *testing.T) {
	if os.Getenv("VINTED_TEST_BROWSER") != "1" {
		t.Skip("set VINTED_TEST_BROWSER=1 to test with a graphical Chrome or Chromium")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: vinted.AccessCookie, Value: "synthetic-access", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: vinted.RefreshCookie, Value: "synthetic-refresh", Path: "/"})
		_, _ = w.Write([]byte(`<a href="/inbox"></a><a href="/member/items/favourite_list"></a><div class="fixture_user-menu-groups"><a href="/member/123">Profile</a></div>`))
	}))
	defer server.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_, port, _ := net.SplitHostPort(address)
	listener.Close()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.Flag("headless", false), chromedp.Flag("remote-debugging-port", port))
	allocator, stopAllocator := chromedp.NewExecAllocator(context.Background(), opts...)
	defer stopAllocator()
	browser, stopBrowser := chromedp.NewContext(allocator)
	defer stopBrowser()
	ctx, cancel := context.WithTimeout(browser, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	if _, err := browserResume(context.Background(), server.URL, "192.0.2.1:1"); err == nil {
		t.Fatal("accepted a non-loopback debugging endpoint")
	}
	if _, err := browserResume(context.Background(), "http://unexpected.invalid", address); err == nil {
		t.Fatal("accepted an unrelated browser tab")
	}
	var stillOpen bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`true`, &stillOpen)); err != nil || !stillOpen {
		t.Fatal("rejected recovery closed the original browser")
	}
	export, err := browserResume(context.Background(), server.URL, address)
	if err != nil {
		t.Fatal(err)
	}
	if export.BrowserUserID != 123 || !hasCookie(export.Cookies, vinted.RefreshCookie) {
		t.Fatal("did not capture the synthetic authenticated session")
	}
	select {
	case <-chromedp.FromContext(browser).Browser.LostConnection:
	case <-time.After(5 * time.Second):
		t.Fatal("browser remained connected after handoff")
	}
}

func TestBrowserMenuAccountStates(t *testing.T) {
	if os.Getenv("VINTED_TEST_BROWSER") != "1" {
		t.Skip("set VINTED_TEST_BROWSER=1 to test with a graphical Chrome or Chromium")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages := map[string]string{
			"/guest":     `<a href="/member/999">Seller</a><a href="/member/signup/select_type">Log in</a>`,
			"/member":    `<a href="/inbox"></a><a href="/member/items/favourite_list"></a><div class="fixture_user-menu-groups"><a href="/member/123">Profile</a></div>`,
			"/closed":    `<div><div><div><a href="/inbox"></a></div></div><a href="/member/items/favourite_list"></a><button onclick="document.getElementById('menu').className='fixture_user-menu-groups'"><img></button><div id="menu"><a href="/member/123">Profile</a></div></div>`,
			"/ambiguous": `<a href="/inbox"></a><a href="/member/items/favourite_list"></a><div class="fixture_user-menu-groups"><a href="/member/123"></a><a href="/member/456"></a></div>`,
		}
		_, _ = w.Write([]byte("<html><body>" + pages[r.URL.Path] + "</body></html>"))
	}))
	defer server.Close()
	opts, err := browserAllocatorOptions()
	if err != nil {
		t.Fatal(err)
	}
	allocator, stopAllocator := chromedp.NewExecAllocator(context.Background(), opts...)
	defer stopAllocator()
	browser, stopBrowser := chromedp.NewContext(allocator)
	defer stopBrowser()
	ctx, cancel := context.WithTimeout(browser, 30*time.Second)
	defer cancel()
	for _, tc := range []struct {
		path string
		want int64
	}{{"/guest", 0}, {"/member", 123}, {"/closed", 123}, {"/ambiguous", 0}} {
		if err := chromedp.Run(ctx, chromedp.Navigate(server.URL+tc.path)); err != nil {
			t.Fatal(err)
		}
		got, err := browserMenuAccount(ctx, server.URL)
		if err != nil || got != tc.want {
			t.Fatalf("%s: id=%d err=%v", tc.path, got, err)
		}
	}
}

// This opt-in test opens a real local browser, but never contacts Vinted.
func TestBrowserLoginLocalBrowser(t *testing.T) {
	if os.Getenv("VINTED_TEST_BROWSER") != "1" {
		t.Skip("set VINTED_TEST_BROWSER=1 to test with a graphical Chrome or Chromium")
	}
	var identityRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: vinted.AccessCookie, Value: "synthetic-access", Path: "/", HttpOnly: true})
			http.SetCookie(w, &http.Cookie{Name: vinted.RefreshCookie, Value: "synthetic-refresh", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`<html><body><a href="/inbox"></a><a href="/member/items/favourite_list"></a><div class="fixture_user-menu-groups"><a href="/member/123">Profile</a></div></body></html>`))
		case "/api/v2/users/current":
			identityRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":123}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	export, err := browserLogin(ctx, server.URL)
	if err != nil {
		t.Fatalf("local browser login: %v", err)
	}
	if !hasCookie(export.Cookies, vinted.AccessCookie) || !hasCookie(export.Cookies, vinted.RefreshCookie) {
		t.Fatal("local browser did not hand off the synthetic session")
	}
	if export.BrowserUserID != 123 || identityRequests.Load() != 0 {
		t.Fatalf("menu account=%d, identity requests=%d", export.BrowserUserID, identityRequests.Load())
	}
}

// Package galleton integrates the official Go SDK with vinted-cli's lifecycle.
// Cookie renewal and storage are exclusively implemented by the pinned daemon.
package galleton

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	sdk "github.com/Microck/galleton/client"
)

const DefaultURL = "http://127.0.0.1:8766"

// Configured selects an externally managed daemon. The default needs no settings.
func Configured() bool {
	return os.Getenv("VINTED_GALLETON_DIR") != "" || os.Getenv("VINTED_GALLETON_URL") != "" || os.Getenv("VINTED_GALLETON_TOKEN_FILE") != ""
}

type Client struct {
	sdk       *sdk.Client
	closeOnce sync.Once
	release   func()
}

// Error retains classification but never includes an upstream message or body.
type Error struct {
	Status     int
	Code       string
	Diagnostic string
	RetryAt    time.Time
}

// protocolDiagnostic never returns untrusted upstream text.
func protocolDiagnostic(message string) string {
	switch message {
	case "The provider returned an invalid or unsupported cookie rotation.":
		return "invalid_cookie_rotation"
	case "The provider returned more cookies than the session limit.":
		return "cookie_limit"
	case "The provider cookie rotation included a rejected replacement cookie.":
		return "replacement_cookie_rejected"
	case "The provider redirected renewal; redirects are intentionally not followed.":
		return "renewal_redirect"
	case "The provider rejected the renewal request.":
		return "renewal_rejected"
	case "Expected a JSON renewal response.":
		return "response_not_json"
	case "Invalid replacement refresh token.":
		return "invalid_refresh_token"
	case "The configured access-token field is missing or invalid.":
		return "invalid_access_token"
	case "Only OAuth Bearer access tokens are supported.":
		return "unsupported_token_type"
	case "Invalid token lifetime.":
		return "invalid_token_lifetime"
	case "Missing absolute token expiry.":
		return "missing_token_expiry"
	case "Invalid absolute token expiry.":
		return "invalid_token_expiry"
	case "The adapter's success check did not pass.":
		return "success_check_failed"
	case "The adapter requires a valid Set-Cookie renewal response.":
		return "missing_set_cookie"
	case "The renewal response did not replace every protected credential cookie.":
		return "protected_cookie_not_replaced"
	case "No renewal evidence: configure a token field, a success field, or require replacement cookies.":
		return "no_renewal_evidence"
	default:
		return "unknown"
	}
}

func (e *Error) Error() string {
	return fmt.Sprintf("galleton returned HTTP %d (%s)", e.Status, e.Code)
}
func IsStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

type Metadata = sdk.Metadata
type Credentials = sdk.Credentials

// Response is one upstream answer relayed by the daemon. Set-Cookie never
// reaches it: the daemon keeps the cookies.
type Response = sdk.Response

// FromEnv is the advanced external-daemon path. It never installs or starts it.
func FromEnv() (*Client, error) {
	file := os.Getenv("VINTED_GALLETON_TOKEN_FILE")
	if file == "" {
		dir := os.Getenv("VINTED_GALLETON_DIR")
		if dir == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				return nil, errors.New("cannot locate the external Galleton token")
			}
			dir = filepath.Join(base, "galleton")
		}
		file = filepath.Join(dir, "api.token")
	}
	token, err := readRegular(file, 4096)
	if err != nil {
		return nil, errors.New("cannot read the external Galleton api.token")
	}
	return New(os.Getenv("VINTED_GALLETON_URL"), string(token))
}

func New(base, token string) (*Client, error) {
	if base == "" {
		base = DefaultURL
	}
	u, err := url.Parse(base)
	if err != nil || u.ForceQuery {
		return nil, errors.New("galleton URL must be a plain loopback HTTP origin")
	}
	client, err := sdk.New(base, token)
	if err != nil {
		return nil, errors.New("galleton requires a literal loopback HTTP origin and a nonempty single-line API token")
	}
	return &Client{sdk: client}, nil
}

func safeError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var e *sdk.Error
	if errors.As(err, &e) {
		out := &Error{Status: e.Status, Code: e.Code}
		if e.Code == "protocol_error" {
			out.Diagnostic = protocolDiagnostic(e.Message)
		}
		if t, perr := time.Parse(time.RFC3339Nano, e.RetryAt); perr == nil {
			out.RetryAt = t
		}
		return out
	}
	return errors.New("galleton could not complete the operation; it may already have completed. Run `vinted auth service status` before retrying")
}
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		if c.release != nil {
			c.release()
		}
	})
}
func (c *Client) Connect(ctx context.Context, id string, in Credentials) (Metadata, error) {
	out, err := c.sdk.Connect(ctx, id, in)
	return out, c.sessionError(ctx, id, err)
}

// A terminal error can be less specific than the stored session diagnostics.
// Query the local daemon without repeating the provider request.
func (c *Client) sessionError(ctx context.Context, id string, err error) error {
	safe := safeError(ctx, err)
	protocol, ok := safe.(*Error)
	if !ok || protocol.Code != "protocol_error" || protocol.Diagnostic != "unknown" {
		return safe
	}
	if meta, statusErr := c.sdk.Status(ctx, id); statusErr == nil && meta.ID == id && meta.Status == "protocol_error" && meta.Error != nil && meta.Error.Code == "protocol_error" {
		protocol.Diagnostic = protocolDiagnostic(meta.Error.Message)
	}
	return protocol
}
func (c *Client) Status(ctx context.Context, id string) (Metadata, error) {
	out, err := c.sdk.Status(ctx, id)
	return out, safeError(ctx, err)
}
func (c *Client) Refresh(ctx context.Context, id string) (Metadata, error) {
	out, err := c.sdk.Refresh(ctx, id)
	return out, c.sessionError(ctx, id, err)
}

// List is every session's metadata, the scheduler's last error included.
func (c *Client) List(ctx context.Context) ([]Metadata, error) {
	out, err := c.sdk.List(ctx)
	return out, safeError(ctx, err)
}

// Request sends one managed request: the daemon attaches the session's
// cookies, keeps whatever the response sets, and relays the answer. It is
// never replayed, here or in the daemon.
func (c *Client) Request(ctx context.Context, id, method, rawURL string, headers map[string]string, body []byte) (Response, error) {
	out, err := c.sdk.Request(ctx, id, method, rawURL, headers, body)
	return out, c.sessionError(ctx, id, err)
}

// Pause stops managed requests and renewals of a provider for d (clamped to
// the daemon's 1 s to 24 h). It only ever extends an existing pause.
func (c *Client) Pause(ctx context.Context, provider string, d time.Duration) error {
	seconds := int((d + time.Second - 1) / time.Second)
	seconds = min(max(seconds, 1), 86400)
	_, err := c.sdk.Pause(ctx, provider, seconds)
	return safeError(ctx, err)
}

// Resume clears a provider pause.
func (c *Client) Resume(ctx context.Context, provider string) error {
	_, err := c.sdk.Resume(ctx, provider)
	return safeError(ctx, err)
}

func (c *Client) Forget(ctx context.Context, id string) error {
	err := safeError(ctx, c.sdk.Forget(ctx, id))
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}
func (c *Client) Shutdown(ctx context.Context) error { return safeError(ctx, c.sdk.Shutdown(ctx)) }

// Ping is a read-only liveness check; it does not acquire or refresh credentials.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.sdk.List(ctx)
	return safeError(ctx, err)
}

# The session engine

The normal workflow is one command:

```sh
vinted auth login --cookies ~/Downloads/cookies.txt
vinted me show
```

[Galleton](https://github.com/Microck/galleton) is a daemon that holds the account's cookies in
an encrypted vault, renews the access token through Vinted's refresh endpoint, keeps the cookies
every response sets, and sends every account request with them attached. Apart from reading the
export during `vinted auth login`, the CLI never holds an account cookie, and it never sees a
renewed one, so no two processes can ever spend the same single-use `refresh_token_web`.
No separate installation, configuration file, port or environment variable is needed. The
design record is [ADR 0003](adr/0003-shared-galleton.md).

## Setup

There is one Galleton per user, shared by every CLI that uses it. The first `vinted auth login`
downloads the release named in `internal/galleton/galleton.json`, which is part of the CLI, and
checks it against the SHA-256 there. If another CLI has already set up the same or a newer
version, the CLI uses that one; an older one is upgraded. Nothing else downloads it: without it,
`auth status` says that nobody is logged in, and searches and other public reads work.

## Login

`vinted auth login --browser` opens a temporary non-incognito Chrome or Chromium profile on a graphical
desktop. Complete sign-in and any verification in the browser. The CLI captures only cookies
for the selected Vinted site after detecting its account menu, closes the browser, and then
imports the Session. The engine must confirm the same account before the profile is saved.
If the page layout changes, automatic detection can fail; use manual import in that case. The temporary
profile is removed on normal exit; an interrupted process may leave it behind. Vinted or an
identity provider may refuse the automated browser. Its Chrome configuration can improve
compatibility with identity providers such as Google, but acceptance is not guaranteed. If Vinted
reports a blocked Session, retrying later, changing networks, or using a VPN may help in some
cases. A VPN is optional and its effectiveness varies. Manual cookie import is another option.
The CLI starts the local browser control connection itself. No developer settings or browser
extension need to be enabled. Chrome or Chromium and a graphical desktop are required.
The Go browser-control libraries are included in the CLI binary; no separate library install is
needed. Chrome or Chromium is only required for `--browser`, not for manual cookie imports or
other commands. Building from source requires the Go toolchain to obtain the module dependencies.

`vinted auth login` parses the export with Galleton's `cookiefile` package: Netscape
`cookies.txt`, Cookie-Editor, EditThisCookie, DevTools and Playwright JSON lists (bare or
wrapped as `{"url": ..., "cookies": [...]}`), or a `Cookie:` header. A whole-browser export is
narrowed to the Vinted sites while parsing, and then to the origins of the profile's site. The
cookies are imported into the engine as a new session, beside the profile's current one, under
an ID derived from the credentials file and the profile name plus a random part. The engine
renews right away, the CLI reads the account through it, and only then does `credentials.toml`
get the new session ID, the account id and the login, and the replaced session is deleted. A
rejected import is removed from the vault again and the profile keeps its previous session.

After a manual import the browser still holds the refresh token the engine just spent. Log out
there (and log in again if you want the website) so the browser gets its own session.

## Lifecycle

Commands load config and credentials without starting anything. The first request that needs
the account connects to the running engine or starts it, and registers this Vinted site with it.
The engine listens on a loopback port that the OS picks. It stops ten minutes after the last
call from any program; the next command starts it again on the same vault. `vinted mcp` keeps it
running for as long as it runs itself. No vinted command stops it, because other programs may be
using it.

Watch checks attach to the engine once per run, so a scheduled watch timer keeps a stored
session renewed even when the watches themselves only read public pages.

## Unattended renewal

Nothing is installed as a service automatically. To keep the engine renewing between commands
and start it again at OS login:

```sh
vinted auth service enable
vinted auth service status
vinted auth service disable
```

This writes a systemd user unit on Linux, a LaunchAgent on macOS, or a logon task on Windows. The
service belongs to the shared engine, so `disable` ends background renewal for every CLI that
uses Galleton, and says so. It deletes no login. Linux user lingering is not enabled, so this is a
login service, not renewal while the machine is off.

## Egress, pacing and blocks

The CLI registers one provider per Vinted site with the engine: `vinted` for `www.vinted.com`,
`vinted-fr`, `vinted-es`, and so on, plus `vinted-custom` for a `VINTED_BASE_URL`.

- **Proxy.** `VINTED_PROXY`, else the config `proxy`, else the one `HTTPS_PROXY` and friends pick,
  is registered with the site and stored encrypted. Renewals and account requests use it and
  never fall back to a direct connection. A command with a different proxy is refused, so a
  session never changes its address by accident. A new login, `vinted config set proxy` and
  `vinted auth refresh --change-proxy` are how you change it.
- **Renewal.** `POST /web/api/auth/refresh` with an empty JSON body and the web app's own
  headers. Both `access_token_web` and `refresh_token_web` must come back in `Set-Cookie`, and
  `expires_in` schedules the next renewal five minutes before expiry. Only a renewal may set
  those two cookies: a page that hands out guest tokens cannot replace them.
- **Cookie scope.** `www.vinted.com` shares the tokens with its gateway `api.www.vinted.com`
  through `.www.vinted.com`; national sites share theirs with `api.vinted.xx` through
  `.vinted.xx`.
- **Blocks.** A Datadome or Cloudflare challenge (Datadome's even when served with HTTP
  200), or a 403 that is not a Vinted JSON error, during a renewal is a temporary refusal:
  the engine keeps the credentials and pauses the whole site for the CLI's cooldown (6 hours),
  also when no vinted process runs.
  When a CLI request is blocked, the CLI starts its cooldown and pauses the engine's provider
  for as long, so no renewal goes out meanwhile. The pause is saved in the vault. The engine
  renews due sessions the moment it starts, and any program may start it, so a pause for a
  stopped engine is written before anything can be sent (`galleton serve --pause`), and every
  command applies the running cooldowns before it starts the engine. A pause lasts at most 24
  hours; a longer cooldown is applied again by the next command that connects.
  `vinted cooldown clear` lifts both.
- **Pacing.** The CLI's request gate (one request per `request_interval`, two seconds by
  default, per site, shared by every process) stays in front of every engine call, and the
  engine spaces its own calls, renewals included, by the same interval.
- **Size.** Requests up to 33 MiB (a 32 MiB photo upload and its multipart envelope) and
  responses up to 16 MiB (catalog pages are about 4 MiB). Connections are reused for account
  requests; renewals always use a fresh one.

## Storage

The shared vault lives in Galleton's own directory: `$XDG_CONFIG_HOME/galleton` on Linux,
`~/Library/Application Support/galleton` on macOS and `%AppData%\galleton` on Windows. The
directory is private (0700) and its files are 0600. The local API token and encryption key there
administer the whole vault, and encryption does not protect against other processes running as
the same user: do not share the directory or put it in public backups. On Windows the user
profile's ACLs have to protect it.

`auth status` and `profile list` stay offline and show `source: "galleton"` and the session
ID. `auth status --check` asks the engine for its state (status, last and next renewal, access
token expiry) and reads the account. `auth refresh` renews now and fails nonzero when Vinted
refuses. `auth logout` and `profile remove` drop the local reference first, then delete the
engine's session, so `credentials.toml` never names a session the engine already deleted. A
deletion that fails stays queued in `credentials.toml` (`forget_galleton_ids`) and the next
command that reaches the engine retries it; this does not log the browser out.

## Upgrading from an older vinted-cli

Versions 0.2 to 0.5 ran an engine of their own in `galleton/` next to `credentials.toml`. The
first command that needs the login stops that engine, moves its sessions and pauses into the
shared one and deletes the old directory. No new login is needed. If you had enabled background
renewal, the old service is replaced by the shared one. If the login or the service cannot move,
the command says so, the old directory stays, and the next command tries again. Logging out, or in
again, also deletes a login that is still in the old directory.

A login never changes its proxy in the move. If the current proxy differs from the one the old
engine used, the command is refused. The old engine did not record the address of its proxy, so
the first command after it stopped is refused as well when it used one: check `VINTED_PROXY` or
the config `proxy`, then run `vinted auth refresh --change-proxy` once.

Restart a running `vinted mcp` or
`vinted watch run` after the update: the old program would start its own engine again.

Older versions kept the cookie jar in `credentials.toml` and refreshed it themselves. This
version never reads those cookies: such a profile shows `needs_login`, every account command
asks for `vinted auth login`, and the next write of `credentials.toml` removes the old cookies.
Import a fresh browser export once.

## Another state directory

`VINTED_GALLETON_DIR` selects another Galleton directory than the shared one, for example to
keep these sessions apart. The CLI sets the engine up there in the same way. It then neither
offers background renewal after a login nor warns about it.

## Renewal protocol diagnostics

For a session engine `protocol_error`, the CLI can report a fixed diagnostic
label derived from the engine's error. It may inspect the local engine status
to obtain a more specific label after import, an explicit refresh or a managed
request; this does not repeat the provider request.
Unrecognized messages receive the `unknown` label. The classification does not
include raw provider messages or cookies and is a troubleshooting hint, not
proof of the cause or confirmation that a login was rejected. It does not
repair the renewal protocol.

For example, the CLI may include this label in a `protocol_error` message:

```text
[diagnostic: renewal_rejected]
```

The label identifies the engine's classification; it does not expose the
provider response or establish why renewal failed.

## Verification

Tests run the real pinned engine: the CLI suite drives every logged-in command through it
against a fake Vinted that rotates its single-use refresh token in `Set-Cookie`. They check
that a block holds the engine, also when another program starts it later, that a different proxy
is refused, that the vault holds no plain-text cookie, that the proxy carries the renewals, and
that a login written by Galleton v0.1.3 moves over. No Vinted account is used in CI.

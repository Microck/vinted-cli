# 0003. One Galleton for every CLI of the user

Date: 2026-12-23
Status: accepted

## Context

ADR 0002 embedded a Galleton daemon in every release binary and ran it privately: the CLI had
its own host process, port, leases, startup locks, vault directory and login service. Other CLIs
did the same, so one user could run several daemons with several services, and each repository
carried the same runtime code. Galleton v0.2.1 runs one daemon per user, sets itself up from a
pinned manifest, and lets each program register its providers while the daemon runs.

## Decision

- The CLI contains `galleton.json` of the Galleton release it needs, its provider definition and
  calls to Galleton's Go client. The client downloads the program once, checks its SHA-256, and
  starts or upgrades the shared daemon. Only a command that needs the login may do that.
- The daemon uses Galleton's default state directory. `VINTED_GALLETON_DIR` selects another.
- One provider per Vinted site, registered when a command connects, with the proxy inside, which
  the vault stores encrypted. Saved sessions refuse another proxy unless the user changes it:
  `config set proxy`, `auth refresh --change-proxy` or a new login.
- The daemon renews due sessions the moment it starts, and any program may start it. A cooldown
  is therefore a saved pause before the daemon can start: under the lock of the cooldown file, the
  CLI pauses a running daemon through its API, or writes the pause of a stopped one with
  `galleton serve --pause`, and only then connects. A new or moved session arrives after its
  site's pause.
- `auth service` manages Galleton's shared login service. No command stops the daemon, and only
  `auth service disable` removes the service.
- A private engine of 0.2 to 0.5 moves over once (`galleton.AdoptPrivate`). Galleton
  does not compare proxies there, so the CLI does, and refuses the move unless the proxy is known
  to be the same or the user confirms it. That code goes when its users have upgraded.

The rest of ADR 0002 stands: the engine owns the cookies, and the CLI's request gate stays in
front of every call.

## Consequences

- The binary is smaller and builds like any Go program. The first login needs access to GitHub.
- When the bot protection blocks a scheduled renewal and no vinted process runs, Galleton pauses
  the site by itself for the CLI's cooldown of 6 hours (`block_pause_seconds`). The next command,
  watch check or MCP server sees the block and starts the CLI's own cooldown.
- Programs that share the daemon run as the same user and can administer the whole vault, as
  they could before.

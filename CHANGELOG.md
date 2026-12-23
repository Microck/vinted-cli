# Changelog

Notable changes are grouped by the release in which they first shipped;
upcoming changes appear under Unreleased.

## Unreleased

<!-- Add changes below this heading before a release. When releasing, move the
     changes under a new `## X.Y.Z - YYYY-MM-DD` heading above the previous
     release, and keep `## Unreleased` above it for future changes. -->

## 0.6.0 - 2026-12-23

### Changed

- The Session engine is now shared by every CLI that uses Galleton (v0.2.1). It
  is no longer part of the binary: the first login downloads it once and checks
  it against a pinned checksum. Your login moves over by itself with the first
  command that needs it, and so does background renewal if you had it on. If you
  use a proxy, you may have to confirm it once with
  `vinted auth refresh --change-proxy`.
  Restart a running `vinted mcp` or `vinted watch run` after the update.
- `auth service disable` turns background renewal off for every CLI that shares
  the engine.
- The engine keeps running for ten minutes after the last command instead of ten
  seconds.

### Added

- `auth refresh --change-proxy` moves a saved login to the current proxy.
  `config set proxy` and a new login do the same.

### Removed

- `auth service run` and `auth service stop`. The engine starts and stops by
  itself.
- `VINTED_GALLETON_URL` and `VINTED_GALLETON_TOKEN_FILE`. Use
  `VINTED_GALLETON_DIR` to select another engine directory.

## 0.5.2 - 2026-12-22

### Fixed

- Keep the Session when Vinted sends a partitioned or non-standard cookie next
  to the login cookies. Before, `auth login` and `auth refresh` failed with
  `invalid_cookie_rotation`, and ordinary requests could end the Session. If a
  Session already failed this way, run `vinted auth login` again. This updates
  the bundled Galleton Session engine to v0.1.3
  ([galleton#8](https://github.com/Microck/galleton/pull/8)).

## 0.5.1 - 2026-12-12

### Fixed

- Restore the Chrome configuration used for interactive sign-in, improving
  which may improve compatibility with identity providers such as Google.

## 0.5.0 - 2026-12-12

### Added

- Sign in through a temporary browser with `auth login --browser`.

## 0.4.0 - 2026-12-07

### Added

- Edit basic fields on an unpublished Draft and publish it when complete
  ([#21](https://github.com/Microck/vinted-cli/pull/21)).
- List the active Profile's unpublished Drafts with `item drafts`
  ([#20](https://github.com/Microck/vinted-cli/pull/20)).
- Append photos to an existing Item without replacing its gallery
  ([#22](https://github.com/Microck/vinted-cli/pull/22)).
- Discover known Item models by Catalog and Brand name or ID, and validate
  model selections before creation
  ([#19](https://github.com/Microck/vinted-cli/pull/19)).

### Fixed

- Recover a safe Session renewal diagnostic after a generic refresh error
  ([#23](https://github.com/Microck/vinted-cli/pull/23)).

## 0.3.0 - 2026-12-07

### Added

- Inspect an unpublished Item with `vinted item draft ID`
  ([#13](https://github.com/Microck/vinted-cli/pull/13)).
- Set a known model when creating an Item with `--model-id` and `--model-name`
  ([#12](https://github.com/Microck/vinted-cli/pull/12)).
- Read the authenticated upload Catalog with `category list --authenticated`
  ([#11](https://github.com/Microck/vinted-cli/pull/11)).
- Classify captured CLI errors locally with `go run ./cmd/vinted-diagnostic`,
  returning fixed labels without printing captured text
  ([#15](https://github.com/Microck/vinted-cli/pull/15)).

### Fixed

- Resolve Item creation and editing categories using the authenticated upload
  Catalog while retaining anonymous public category reads
  ([#11](https://github.com/Microck/vinted-cli/pull/11)).
- Preserve the original HTTP status for Session renewal protocol failures and
  report safe diagnostic labels without exposing upstream error text
  ([#14](https://github.com/Microck/vinted-cli/pull/14)).
- Generate Markdown-lint-compliant command reference pages
  ([#10](https://github.com/Microck/vinted-cli/pull/10)).

## 0.2.4 - 2026-10-24

### Fixed

- Keep public reads independent of a stale account Session, while authenticated
  requests remain on the Session engine ([#9](https://github.com/Microck/vinted-cli/pull/9)).
- Preserve protocol-error diagnostics and distinguish stored Sessions from
  successful authenticated checks in status and doctor output.
- Update the Homebrew release hook for GoReleaser 2.19.

## 0.2.3 - 2026-10-19

### Added

- Add deterministic browser coverage for the documentation site.

### Fixed

- Deduplicate repeated Item IDs in Search Watch updates while retaining the
  first payload ([#7](https://github.com/Microck/vinted-cli/pull/7)).
- Support the documented Node 22 and Node 24 versions in browser tooling.

## 0.2.2 - 2026-10-19

### Added

- Offer background Session renewal after interactive login, with flags to
  select the behavior without a prompt ([#6](https://github.com/Microck/vinted-cli/pull/6)).
- Warn in auth status and doctor when a login is nearing expiry without a
  renewal service.

## 0.2.1 - 2026-10-19

### Changed

- Update the bundled Galleton Session engine to v0.1.1.

### Fixed

- Recognize renewal challenges served with HTTP 200 as blocks and preserve
  cooldowns during engine startup.
- Save logout and Profile removal before deleting engine Sessions, and retry
  failed deletions ([#5](https://github.com/Microck/vinted-cli/pull/5)).
- Stop `chat open` when the engine reports a renewal block.

## 0.2.0 - 2026-10-19

### Added

- Bundle Galleton v0.1.0 to hold and renew Sessions in an encrypted vault,
  and provide an auth service for unattended renewal
  ([#1](https://github.com/Microck/vinted-cli/pull/1)).
- Coordinate Session engine requests and renewal with the CLI's cooldowns,
  pacing and proxy configuration.
- Preserve unreadable optional API fields in `unparsed` output.
- Ask for a domain when a cookie export contains logins for multiple sites.

### Changed

- Move Session storage and renewal from the CLI to the Session engine;
  existing Profiles from earlier versions require a fresh login.

### Fixed

- Keep `item show` working when optional response fields have an unexpected
  shape ([#2](https://github.com/Microck/vinted-cli/issues/2)).

## 0.1.0 - 2026-10-18

### Added

- Search the Catalog and inspect Items, Members, Brands and filters.
- Import browser Sessions, manage Profiles, Favorites and the account wardrobe.
- Create, edit, hide and delete Items, including saving Drafts.
- Read and send Messages, manage Offers and reserve Items in Conversations.
- Watch Searches, Items and Members; deliver Events through configured Sinks.
- Provide MCP integration, agent documentation, shell completion, multiple
  output formats, diagnostics and update commands.
- Apply request pacing, cooldowns and budgets to marketplace requests.

# Changelog

Notable changes are grouped by the release in which they first shipped.

## 0.3.0 - Unreleased

Proposed next minor version; its contents depend on changes accepted before
release. The released CLI version is set by its Git tag. See
[ROADMAP.md](ROADMAP.md) for proposed work.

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

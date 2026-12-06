# Roadmap

This document records proposed work, not a commitment to ship a feature or a
release date. Scope and priority are subject to maintainer review.

## Proposed 0.3.0

The next minor version is a candidate for backward-compatible enhancements.
Only accepted and merged changes should be included in its release notes.

- Use the authenticated upload Catalog while preserving public reads
  ([#11](https://github.com/Microck/vinted-cli/pull/11)).
- Support known models when creating Items
  ([#12](https://github.com/Microck/vinted-cli/pull/12)).
- Inspect a Draft by ID ([#13](https://github.com/Microck/vinted-cli/pull/13)).
- Report safe Session protocol diagnostics
  ([#14](https://github.com/Microck/vinted-cli/pull/14)).
- Classify captured errors locally without exposing raw output
  ([#15](https://github.com/Microck/vinted-cli/pull/15)).
- Make generated command reference pages pass Markdown lint
  ([#10](https://github.com/Microck/vinted-cli/pull/10)).

## Ideas for later

- Discover and validate model options for the selected Catalog and Brand.
- List, edit and publish Drafts through the CLI.
- Append photos without replacing an Item's existing gallery.
- Investigate Session renewal protocol failures against sanitized evidence.

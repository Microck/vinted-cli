# Edit and publish a Draft

Use the active Profile's Session to change a Draft's basic fields:

```bash
vinted item draft-edit 123456789 --title "Updated title" --price 25
```

Example JSON output after a successful edit:

```json
{
  "action": "edited",
  "item": 123456789,
  "ok": true
}
```

Only supplied fields change. `--description` is also supported. The command
reads the current upload state and preserves its other supported fields,
including photos, attributes and known models. It refuses to write when the
state cannot be reconstructed safely; use the web form for unsupported shapes.
Currently these include custom models, custom parcels, book details and
measurement units. A request can still be rejected by Vinted's validation.

To publish a completed Draft, inspect it first and then confirm publication:

```bash
vinted item draft 123456789
vinted item draft-publish 123456789
```

Example JSON output after confirmation and successful publication:

```json
{
  "action": "published",
  "draft_id": 123456789,
  "ok": true
}
```

Pass `--yes` for non-interactive publication. Vinted may reject incomplete
Drafts. A server error, lost response or unexpected success response can leave
the result of an edit or publication uncertain. Inspect the Draft and Item
before attempting the operation again.

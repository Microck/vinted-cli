# Inspect an Item Draft

Read a Draft by its numeric ID using the active Profile's Session:

```bash
vinted item draft 123456789
```

The command returns the ID, title, description, currency, price, Catalog ID,
and model name when available. It does not expose the IMEI. Descriptions may
still contain private information; review output before sharing it.

The command reads the authenticated edit page, whose format can change. It
rejects an Item that is not a Draft. See [Edit and publish a Draft](draft-editing.md)
for changing or publishing a Draft.

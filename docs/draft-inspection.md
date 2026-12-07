# Inspect an Item Draft

List one page of the active Profile's Drafts:

```bash
vinted item drafts --page 1 --limit 20
```

The result includes the returned page and totals. An incomplete list or
pagination response is reported as an error rather than an empty page.

For example, `vinted item drafts --limit 1` can return this JSON:

```json
{
  "items": [
    {
      "id": 123456789,
      "title": "Vintage mobile phone",
      "price": 45,
      "currency": "EUR",
      "favorites": 0,
      "reserved": false,
      "sold": false,
      "hidden": false,
      "favorited": false,
      "promoted": false,
      "url": ""
    }
  ],
  "page": 1,
  "total_pages": 2,
  "total": 2
}
```

For a table, use `vinted item drafts --limit 1 --format pretty`:

```text
ID         PRICE        TITLE                 BRAND  SIZE  URL
123456789  45.00 EUR    Vintage mobile phone
page 1 of 2 (2 items); more: --page 2
```

The table shows a next-page hint only when more pages are available. JSON
leaves out `total` and `total_pages` when they are zero, as for an empty Draft
list, so scripts should treat a missing field as zero. Fields and values depend
on the Drafts returned by Vinted.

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

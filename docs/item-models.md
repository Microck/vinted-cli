# Item models

Some catalogs require a model when creating an Item. Browse or search the
authenticated upload form's options using a Catalog and Brand name or ID:

```bash
vinted item models --catalog "Mobile phones" --brand Nokia --search "Nokia 9300"
vinted item models --catalog 3661 --brand 175494 --page 2
```

For example, a search can return the following JSON (the IDs are illustrative):

```json
{
  "models": [
    {
      "id": 123,
      "name": "Nokia 9300",
      "has_children": false,
      "metadata": {
        "collection_id": 456
      }
    }
  ]
}
```

Search results do not include pagination. Use `metadata.collection_id` as
`--model-id` and the matching `name` as `--model-name`.

Catalog names and IDs must identify a leaf in the authenticated upload tree.
If a name is ambiguous, use its full path or numeric ID. Brand names are resolved
against the selected Catalog's upload form; use an ID if a Brand name is
ambiguous. The names Vinted returns depend on the Profile's site and language;
use the names shown by that site.

For a known model, add both its collection ID and its name to the other
required create flags:

```bash
--model-id 123 --model-name "Example model"
```

The CLI checks the name and collection ID against Vinted's search results for
the selected Catalog and Brand before uploading photos. Provide `--brand` when
using a model. If the search does not return the exact pair, the CLI cannot
verify it and stops. Parent models and other model types are not supported.

When no model is supplied, the CLI omits the field. In a single test for the
mobile phone Catalog, Vinted also accepted an explicit `null` when saving a
Draft; this does not establish that publishing or other Catalogs accept it.

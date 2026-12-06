# Item models

Some catalogs require a model when creating an Item. For a known model, add
both the model's collection ID and its name to the other required create flags:

```bash
--model-id 123 --model-name "Example model"
```

The values are sent together as a known model. The CLI does not validate that
they match each other, the Brand, or the Catalog. Obtain both from the relevant
Vinted upload form and use the exact model; do not infer IDs. This interface
does not support parent models or other model types.

When no model is supplied, the CLI omits the field. In a single test for the
mobile phone Catalog, Vinted also accepted an explicit `null` when saving a
Draft; this does not establish that publishing or other Catalogs accept it.

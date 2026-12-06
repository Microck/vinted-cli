# Upload catalog

`vinted category list` reads the public catalog by default. To inspect the catalog
available to the signed-in account when creating or editing an Item, use:

```bash
vinted category list --authenticated
```

This requires a configured Profile and Session. Item creation and editing use
the authenticated upload catalog as well. Catalogs may differ between the
public and upload flows and between Vinted sites; use the ID returned for the
intended Profile. Normal pacing and cooldown rules apply.

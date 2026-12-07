# Item photos

Use `item edit --append-image FILE` to add photos after the existing gallery.
Repeat the flag to add more than one file, in order:

```bash
vinted item edit 123456789 --append-image detail.jpg --append-image label.jpg --format pretty
```

Example output after a successful edit:

```text
id     123456789
title  Vintage mobile phone
price  45.00 EUR
state  available
```

The result describes the Item; inspect the gallery to verify the photos.

The command reads the editable Item first and refuses to upload if it cannot
safely identify the existing photos and their orientations. When necessary, it
reads the authenticated edit page to obtain orientations and checks that both
sources describe the same gallery. If any upload fails, it does not submit the
Item edit. Uploaded temporary photos may remain on Vinted after a failure.
If the edit's outcome is uncertain, inspect the Item gallery before retrying;
the photos may already have been added.

`--image` replaces the gallery and cannot be combined with `--append-image`.

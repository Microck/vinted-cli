# Local error classification

`vinted-diagnostic` classifies captured stderr using fixed labels. It does not
run commands, access accounts, refresh sessions, or make network requests.
It does not print the input, but the input may contain sensitive data.

```text
go run ./cmd/vinted-diagnostic --exit-code 7 < captured-stderr.txt
```

Avoid storing raw output unless needed and protect and remove any capture
promptly. A classification describes observed signals; it does not prove that
Vinted changed its API. Inputs larger than 1 MiB are rejected.

The JSON result contains the supplied exit code and its category, and may also
contain a diagnostic label or signals from a fixed vocabulary. An unrecognized
diagnostic is reported as `not_available`. These labels help distinguish known
error patterns; they do not inspect an API response schema or establish the
underlying cause.

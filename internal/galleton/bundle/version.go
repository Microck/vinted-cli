// Package bundle identifies the exact upstream engine used by both the SDK and daemon.
package bundle

import _ "embed"

//go:embed LICENSE
var License []byte

const Module = "github.com/Microck/galleton"
const Version = "v0.1.3"
const Sum = "h1:l9/+40nlCtaGtFwsM0wcGVVGxJqLz7MXYAesXyXSi1Y="
const ModSum = "h1:hp07LS66wDIysy70Z7P0Q7WOZEFP63hYsVC7gx4B+yk="

// EngineVersion is what the pinned daemon reports from /v1/health.
const EngineVersion = "0.1.3"

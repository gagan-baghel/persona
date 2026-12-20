// Package telemetry is what Persona's programs may send to an OTLP Collector, and the egress that holds all of it.
// Sending is off unless the operator configures a Collector. Only allowlisted names leave: every span name, metric
// name and attribute key is declared here with the kind of value it takes (a closed set, a number, a boolean, a route
// template, a short token), and testdata/allowlist.txt lists them all, so a new one shows in review. Attributes
// outside the list, and values that do not fit their key, are dropped. Free text (a log line) leaves only scrubbed:
// errreport's scrubbing (quoted spans, secrets, emails, addresses, home directories, machine names), then every path,
// every run of non-ASCII text and every long number taken out, and the rest cut to TextMost characters. Text a
// person wrote reaches a log line only quoted (%q), so it is one of the quoted spans scrubbing takes out. The web
// app's own spans, which its manager takes (web.go), leave through the same egress under service.name persona-web.
// A node's spans may leave through its manager instead of a Collector of its own (relay.go): the node's egress first,
// and the manager's again, which pulls them (nodespans.go) and sends them under persona-node.
//
// Nothing outside this package imports the OpenTelemetry SDK, its exporters, bridges or contrib instrumentation
// (archguard TestOTelSDKOnlyInTelemetry), so whatever leaves goes through here.
//
//persona:layer library
package telemetry

# 6. W3C Trace Context on telemetry delivery (proposed)

## Status

Proposed — design only, not implemented. Depends on [ADR 0005](0005-async-usage-telemetry.md).

## Context

When a workstation's telemetry fails to arrive, the only way to find the matching request on the receiving side is by time and tenant. The receiver logs `trace_id` from the W3C Trace Context standard, the format OpenTelemetry uses.

## Decision

- Every delivery attempt by `telemetry-flush` carries a fresh W3C Trace Context:
  - `http` sink: request header `traceparent: 00-<trace-id>-<parent-id>-01`;
  - `exec` sink: environment variable `TRACEPARENT` with the same value, following the OpenTelemetry convention for environment propagation.
- `trace-id` (16 bytes) and `parent-id` (8 bytes) come from `crypto/rand`, lowercase hex; never all zeros. Standard library only ([ADR 0001](0001-stdlib-only.md)).
- One trace per attempt: a retried batch gets a new `trace-id`.
- The outcome of the last attempt is written to `last-flush.json` in the telemetry directory: time, sink, result (HTTP status or exit code), `trace_id`. Overwritten on every attempt.
- `doctor` shows the content of `last-flush.json`.

## Consequences

- A developer can hand the `trace_id` from `doctor` to whoever runs the receiver, who finds the request in its logs directly.
- No tracing SDK, no new dependency: the header is generated, not collected or exported.
- `last-flush.json` holds no personal data and no event content.

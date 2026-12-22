# ADR-006: Modern Idiomatic Go Stack (`chi`, `pgx/v5`, `sqlc`, `shopspring/decimal`)

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Non-standard HTTP frameworks (`fasthttp`/Fiber) break standard `net/http` middleware and OpenTelemetry conventions; `lib/pq` is in maintenance mode; `float64` introduces binary rounding inaccuracies in clinical dose calculations.

## Decision
Standardize on:
- **`chi/v5`** (`net/http`-native) with strict JSON decoding (`DisallowUnknownFields` + trailing token rejection) and RFC 9457 Problem Details.
- **`pgx/v5` + `sqlc`** for compile-time SQL verification and zero-reflection query execution.
- **`shopspring/decimal`** (`NUMERIC` in PostgreSQL) for all strengths, weights, CrCl, eGFR, and dosing guardrails.
- **Modern Go stdlib**: `log/slog`, `embed.FS`, `signal.NotifyContext`, `slices`, `maps`, `cmp`, `strings.SplitSeq`.

## Consequences
- Zero SQL injection surface; compile-time drift detection in CI via `sqlc`.
- Seamless compatibility with Prometheus, OpenTelemetry, and standard Go tooling.

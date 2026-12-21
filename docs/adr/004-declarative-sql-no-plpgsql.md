# ADR-004: Declarative PostgreSQL + Pure Go (Zero PL/pgSQL)

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Placing clinical or workflow logic in PostgreSQL stored procedures splits domain rules across two languages, complicates unit testing, and breaks OpenTelemetry visibility.

## Decision
Keep all procedural, clinical, and ETL orchestration logic in **pure Go** (`shopspring/decimal`, `go test -race`). Rely strictly on **declarative PostgreSQL**: `CHECK` constraints, foreign keys, `GENERATED ALWAYS AS (...) STORED` search vectors, recursive CTEs, and a partial unique index (`WHERE is_active = TRUE`) to enforce a single active dataset snapshot.

## Consequences
- 100% of clinical CDS rules run in pure, deterministic, I/O-free Go unit tests.
- Database layer remains transparent, `sqlc`-verified, and easy to reason about.

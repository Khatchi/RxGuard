# ADR-005: Pragmatic DDD inside Clean Handler → Service → Repository Layering

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Drug knowledge endpoints (search, lookup, code resolution, FHIR projection) are read-only reference queries, whereas Clinical Decision Support (DDI, renal/weight dosing, beta-lactam R1 allergy cross-reactivity, CPIC PGx) encodes dense clinical invariants. Heavy Java-style tactical DDD (Aggregate Roots, Factories, Domain Events) adds unnecessary ceremony to read-only lookups, while anemic CRUD blurs clinical logic into HTTP handlers.

## Decision
- Use **simple Handler → App Service → Repository layering** for read-heavy catalog, search, code-resolution, and FHIR endpoints.
- Apply **Pragmatic DDD** (Bounded Contexts, Ubiquitous Language, immutable Value Objects like `NormalizeNDC`, and pure I/O-free Domain Services under `internal/domain/cds/*`) for the clinical core.
- Keep interfaces small and **consumer-owned** (`KeyLookup`, `Limiter`, `Cache`, `ReadinessChecker`).

## Consequences
- Every CDS engine runs deterministically in microseconds with zero database or HTTP mocks required.
- Codebase remains idiomatic Go with minimal indirection.

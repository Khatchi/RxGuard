# ADR-001: PostgreSQL 16 + Redis Only (No Polyglot Datastore Sprawl)

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Drug knowledge APIs span relational entities (substances, combination formulations, external code crosswalks), semi-structured regulatory sections (FDA PLLR pregnancy/lactation monographs), hierarchical classifications (WHO ATC trees), and typo-tolerant full-text drug search. Adding MongoDB, Elasticsearch, and Neo4j introduces distributed consistency bugs, 5x ETL pipelines, and heavy operational complexity.

## Decision
Use **PostgreSQL 16** as the single system of record (normalized relational core + `JSONB` for regional/monograph sections + `pg_trgm`/`tsvector` GIN indexes + recursive CTEs) paired with **Redis 7** solely for atomic rate limiting and dataset-version-namespaced response caching.

## Consequences
- Single ACID transaction boundary for atomic dataset snapshot publishing.
- Simple local setup (`docker compose up`) and `testcontainers-go` integration tests.
- Revisit trigger: introduce OpenSearch/Meilisearch only if search p95 exceeds 50ms at >500k clinical products or requires advanced clinical synonym ranking beyond `pg_trgm`.

# RxGuard — Drug Knowledge & Clinical Decision Support (CDS) API

> **Medical & Informational Disclaimer**: RxGuard is a software engineering portfolio and reference Clinical Decision Support (CDS) project. It is **not** medical advice, is **not** intended for direct patient care, and is **not** an FDA-cleared medical device. Always verify clinical decisions against current official prescribing information and licensed clinical judgment.

## Overview

**RxGuard** is a stateless, PHI-free **Drug Knowledge & Clinical Decision Support (CDS) API** written in **Go**, backed by **PostgreSQL 16** (declarative relational schema + `JSONB` + `pg_trgm`/`tsvector`, zero PL/pgSQL) and **Redis 7**.

### Key Engineering & Clinical Highlights
- **ISO IDMP / RxNorm Layered Model**: Properly models M:N combination drugs (e.g., Amoxicillin/Clavulanate), salt-vs-base moieties (Basis of Strength), UCUM units, and modern FDA PLLR sections.
- **Pure-Go Deterministic CDS Engine**: Zero-I/O, exact-decimal (`shopspring/decimal`) clinical calculators (Devine IBW, AdjBW, Mosteller BSA, Cockcroft-Gault CrCl, CKD-EPI 2021 eGFR) and rule-based directional CYP450 & multi-drug DDI checking.
- **Clinical Safety by Design**: Non-silent `unmapped_inputs`, explicit `"none"` severity on clean regimens, citations on every clinical rule, and strict PHI-free logging.
- **Idempotent Snapshot ETL**: Atomic `dataset_versions` publishing enforced declaratively via a PostgreSQL partial unique index (`WHERE is_active = true`).

## Quick Start

```bash
# 1. Boot PostgreSQL 16 + Redis 7
make up

# 2. Run migrations & publish the 15-drug clinical stress-test seed
make migrate
make seed

# 3. Start the API server on :8080
make run-api

# 4. Run unit & golden clinical tests
make test
```

## Documentation
- [Architecture Blueprint](docs/architecture-blueprint.md)
- [OpenAPI 3.1 Specification](api/openapi.yaml)
- [Architecture Decision Records](docs/adr/)

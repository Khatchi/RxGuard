# RxGuard — Drug Knowledge & Clinical Decision Support (CDS) API

[![CI](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml/badge.svg)](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

> **Medical & Informational Disclaimer**: RxGuard is a software engineering portfolio and reference Clinical Decision Support (CDS) project. It is **not** medical advice, is **not** intended for direct patient care, and is **not** an FDA-cleared medical device. Always verify clinical decisions against current official prescribing information and licensed clinical judgment.

## Why RxGuard?

**RxGuard** is a stateless, PHI-free **Drug Knowledge & Clinical Decision Support (CDS) API** written in modern idiomatic **Go**, backed by **PostgreSQL 16** (declarative SQL, zero PL/pgSQL) and **Redis 7**. It is engineered to bridge senior backend systems design with real clinical pharmacy rigor:

- **ISO IDMP / RxNorm Layered Domain Model**: Correctly models M:N combination drugs (e.g., Amoxicillin 875 mg / Clavulanate 125 mg), salt-vs-base Basis of Strength (e.g., Amlodipine besylate → Amlodipine base), UCUM units, and modern FDA PLLR monographs (replacing deprecated pregnancy letter categories).
- **Pure-Go Deterministic 5-Engine CDS Core** (`shopspring/decimal`, zero I/O, `go test -race`):
  1. **Clinical Metrics**: Devine IBW, Adjusted Body Weight (40% factor when ABW > 120% IBW), Mosteller BSA, Cockcroft-Gault CrCl (auto-selecting ABW/IBW/AdjBW with formula transparency), and CKD-EPI 2021 race-free eGFR.
  2. **Drug-Drug Interactions (DDI)**: Directional `precipitant`/`object` CYP450 pairs, class-level rules, route exclusions (oral ibuprofen triggers "Triple Whammy" AKI; topical diclofenac does not), and multi-drug group patterns.
  3. **Renal & Weight Dosing**: eGFR vs. CrCl tier evaluation, weight-based mg/kg ranges, and hard single/daily ceiling guardrails (including renal-capped daily limits).
  4. **Beta-Lactam R1 Side-Chain Allergy Engine**: Exact active-moiety matching (catches combination products), R1 side-chain cross-reactivity (`negligible` returned as explicit `severity: "info"` reassurance without raising `highest_severity`, client-filterable via `min_risk_level`), and mandatory escalation for severe delayed non-IgE reactions (`SJS/TEN`, `DRESS`, `SCAR`).
  5. **CPIC Level A Pharmacogenomics (PGx)**: `CYP2C19`, `SLCO1B1`, `CYP2C9` gene-drug guidance with shorthand phenotype normalization (`PM`/`IM`/`UM`/`PF`/`DF`).
- **Clinical Safety & Auditability**: Strictly PHI-free logging, non-silent `unmapped_inputs`, `highest_severity: "none"` on clean regimens, primary PubMed/DailyMed/CPIC citations, immutable `dataset_versions` snapshots, and a **7-check ETL Clinical Verification Gate** that blocks atomic promotion if any golden clinical safety assertion fails.
- **Healthcare Interoperability & Multi-Region**: Read-only **HL7 FHIR R4 `MedicationKnowledge`** (`application/fhir+json`, `ETag`/`304`, `OperationOutcome`) and multi-country products mapping US **FDA `NDC`** and **Health Canada `DIN`** onto shared canonical clinical concepts.

---

## Architecture

```mermaid
flowchart LR
    Client["API Client / EHR / CLI"] --> MW

    subgraph API["Go HTTP Service (cmd/api)"]
        MW["Middleware Chain:\nOTel Trace -> Metrics -> Recovery -> PHI-Safe Log\n-> SHA-256 Auth -> Atomic Redis Lua RateLimit"]
        REST["REST v1 (OpenAPI 3.1)\n/v1/drugs, /v1/substances,\n/v1/codes/resolve, /v1/datasets/current"]
        CDS["Stateless CDS Endpoints\n/v1/cds/regimen-review\n/v1/cds/{metrics,interactions,dosing,allergies,pgx}"]
        FHIR["HL7 FHIR R4 Adapter\n/fhir/r4/MedicationKnowledge/{id}"]
        DOCS["Public Ops & Docs\n/healthz, /readyz, /metrics, /docs, /openapi.yaml"]
        ENGINE["Pure-Go CDS Engines\n(Zero I/O, shopspring/decimal)"]
        MW --> REST
        MW --> CDS
        MW --> FHIR
        CDS --> ENGINE
    end

    subgraph Data["Storage Layer"]
        PG[("PostgreSQL 16\nDeclarative SQL + pg_trgm/tsvector + JSONB")]
        RD[("Redis 7\nAtomic Lua Rate Limit + Versioned Cache")]
    end

    REST --> PG
    REST --> RD
    CDS --> PG
    FHIR --> PG
    MW --> RD
```

---

## API Surface

| Auth | Method & Path | Description |
| :--- | :--- | :--- |
| Public | `GET /healthz`, `GET /readyz`, `GET /metrics` | Liveness, Postgres+Redis readiness, Prometheus metrics |
| Public | `GET /docs`, `GET /openapi.yaml` | Interactive Scalar OpenAPI 3.1 UI and raw spec |
| API Key | `GET /v1/datasets/current` | Active snapshot version, source manifest & licenses (`ETag`/`304`) |
| API Key | `POST /v1/codes/resolve` | Batch resolve `RXNORM`, `NDC` (10→11-digit), `DIN`, `UNII`, `ATC` |
| API Key | `GET /v1/drugs/search?q=&atc=&country=&route=` | Hybrid `tsvector` + `pg_trgm` typo-tolerant fuzzy search |
| API Key | `GET /v1/drugs/{id}?include=ingredients,products&country=` | Canonical drug, M:N ingredients, US/CA products (`ETag`/`304`) |
| API Key | `GET /v1/substances/{id}` | Moiety identity, salt links, classes, PK/CYP450 & clinical flags |
| API Key | `POST /v1/cds/metrics/calculate` | IBW, AdjBW, Mosteller BSA, Cockcroft-Gault CrCl, CKD-EPI 2021 |
| API Key | `POST /v1/cds/interactions/check` | Pairwise, class, CYP450, route-aware & multi-drug DDI engine |
| API Key | `POST /v1/cds/dosing/evaluate` | Renal tiers (eGFR/CrCl), weight targets & single/daily caps |
| API Key | `POST /v1/cds/allergies/check` | Exact moiety, R1 side-chain cross-reactivity & SCAR escalation |
| API Key | `POST /v1/cds/pgx/check` | CPIC Level A gene-drug evaluator (`CYP2C19`, `SLCO1B1`, `CYP2C9`) |
| API Key | `POST /v1/cds/regimen-review` | **Flagship** unified 5-engine Medication Regimen Review |
| API Key | `GET /fhir/r4/MedicationKnowledge/{id}` | HL7 FHIR R4 read-only projection (`application/fhir+json`, `ETag`/`304`) |

---

## Measured Performance Benchmarks

Measured locally on an Intel Core i5-4310U (2.00 GHz) against live PostgreSQL 16 + Redis 7 with SHA-256 auth, atomic Redis Lua rate limiting, Prometheus metrics, and OpenTelemetry tracing enabled:

| Benchmark | Measured Result | Target SLO |
| :--- | :--- | :--- |
| **Pure-Go 5-Engine CDS Core** (`BenchmarkReview_FullGeriatricRegimen`) | **19.7 µs/op** (~50,670 reviews/s/core, 5.9 KB, 133 allocs) | < 1 ms |
| `GET /v1/drugs/search?q=simvasttin` (`pg_trgm` fuzzy typo search) | **p50: 8.14 ms · p95: 11.19 ms** | p95 < 50 ms |
| `GET /v1/drugs/{id}?include=ingredients,products` (Redis cached) | **p50: 6.50 ms · p95: 9.83 ms** | p95 < 50 ms |
| `GET /fhir/r4/MedicationKnowledge/{id}` | **p50: 8.12 ms · p95: 34.12 ms** | p95 < 50 ms |
| `POST /v1/cds/regimen-review` (cross-border 4-drug + allergy + PGx + renal) | **p50: 54.32 ms · p95: 98.18 ms** | p95 < 100 ms |

Reproduce with `make bench` and `tests/load/regimen_review.js` (`k6`).

---

## Quick Start (< 60 Seconds)

```bash
# 1. Start PostgreSQL 16 (port 5439) and Redis 7 (port 6380)
make up

# 2. Apply embedded migrations & publish the verified multi-region clinical seed (7-check gate)
make migrate
make seed

# 3. Provision a developer API key (shown once; stored as SHA-256 hash)
export API_KEY=$(make create-key | tail -n 1)

# 4. Start the API server on http://localhost:8080
make run-api
```

Open interactive OpenAPI 3.1 docs at **`http://localhost:8080/docs`**, or test a cross-border Canadian `DIN` + US `RXNORM` regimen review from the terminal:

```bash
curl -sS -X POST http://localhost:8080/v1/cds/regimen-review \
  -H "Content-Type: application/json" \
  -H "X-API-Key: $API_KEY" \
  -d '{
    "medications": [
      {"system": "DIN", "code": "02238682"},
      {"system": "RXNORM", "code": "198051"},
      {"system": "RXNORM", "code": "860975", "dose": {"value": "1000", "ucum": "mg", "frequency": "BID"}},
      {"system": "RXNORM", "code": "1665093"}
    ],
    "allergies": [{"system": "UNII", "code": "804826J2HU", "reaction_type": "ige_anaphylaxis"}],
    "genotypes": [{"gene": "CYP2C19", "phenotype": "PM"}],
    "patient": {"age_years": 68, "sex": "female", "weight_kg": "92.0", "height_cm": "162.0", "serum_creatinine_mg_dl": "1.6"}
  }' | jq
```

### Testing & Verification
```bash
make test              # Race-checked unit & pharmacist golden clinical tests (11 packages)
make test-integration  # End-to-end suite against live PostgreSQL 16 + Redis 7
make verify            # Standalone 7-check ETL Clinical Verification Gate
make bench             # Pure-Go CDS engine benchmarks
make vet               # go vet + sqlc vet
```

---

## Architecture Decision Records (ADRs)
- [ADR-001: PostgreSQL 16 + Redis Only](docs/adr/001-postgres-and-redis-only.md)
- [ADR-002: ISO IDMP / RxNorm Layered Drug Model](docs/adr/002-iso-idmp-rxnorm-domain-model.md)
- [ADR-003: Stateless PHI-Free Boundary & Transparent Rule-Based CDS](docs/adr/003-phi-free-and-transparent-cds.md)
- [ADR-004: Declarative PostgreSQL + Pure Go (Zero PL/pgSQL)](docs/adr/004-declarative-sql-no-plpgsql.md)
- [ADR-005: Pragmatic DDD inside Clean Layering](docs/adr/005-pragmatic-ddd-layered-go.md)
- [ADR-006: Modern Idiomatic Go Stack](docs/adr/006-modern-idiomatic-go-stack.md)
- [ADR-007: Hybrid "Clinical Rules-as-Code" Engine](docs/adr/007-clinical-rules-as-code.md)
- [Full Master Blueprint](docs/architecture-blueprint.md)

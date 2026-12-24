# RxGuard — Drug Knowledge & Clinical Decision Support (CDS) API

[![CI](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml/badge.svg)](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

> **Medical & Informational Disclaimer**: RxGuard is a software engineering portfolio and reference Clinical Decision Support (CDS) project. It is **not** medical advice, is **not** intended for direct patient care, and is **not** an FDA-cleared medical device. Always verify clinical decisions against current official prescribing information and licensed clinical judgment.

## Why RxGuard?

**RxGuard** is a stateless, PHI-free **Drug Knowledge & Clinical Decision Support (CDS) API** written in modern idiomatic **Go**, backed by **PostgreSQL 16** (declarative SQL, zero PL/pgSQL) and **Redis 7**. It bridges senior backend systems design with real clinical pharmacy rigor—scaling from a fast local seed to the **entire 139,051-record US FDA NDC database** (`24,285` canonical clinical drugs, `111,166` marketed products, `211,218` normalized 11-digit NDC packages) plus multi-region **Canada (`DIN`)**, **UK (`NHS dm+d` / `SNOMED_CT`)**, and **EU (`EMA`)** catalogs:

- **ISO IDMP / RxNorm Layered Domain Model**: Correctly models M:N combination drugs (e.g., Amoxicillin 875 mg / Clavulanate 125 mg), salt-vs-base Basis of Strength (e.g., Amlodipine besylate → Amlodipine base), `NUMERIC(14, 6)`-safe UCUM units, and modern FDA PLLR monographs (replacing deprecated pregnancy letter categories).
- **Pure-Go Deterministic 5-Engine CDS Core** (`shopspring/decimal`, zero I/O, in-memory per-version rule cache, `go test -race`):
  1. **Clinical Metrics**: Devine IBW, Adjusted Body Weight (40% factor when ABW > 120% IBW), Mosteller BSA, Cockcroft-Gault CrCl (auto-selecting ABW/IBW/AdjBW with formula transparency), and CKD-EPI 2021 race-free eGFR.
  2. **Drug-Drug Interactions (DDI)**: Directional `precipitant`/`object` CYP450 pairs, ONC High-Priority DDIs, additive QTc prolongation, class-level rules, route exclusions (oral ibuprofen triggers "Triple Whammy" & vancomycin AKI; topical diclofenac does not), and multi-drug group patterns.
  3. **Renal, Weight & Geriatric Dosing**: eGFR vs. CrCl tier evaluation, weight-based mg/kg ranges, hard single/daily ceiling guardrails, and AGS Beers Criteria 2023 geriatric precautions.
  4. **Beta-Lactam R1 Side-Chain Allergy Engine**: Exact active-moiety matching (catches combination products), complete 2022 R1 side-chain cross-reactivity matrix (including ceftazidime↔aztreonam shared R1; `negligible` returned as explicit `severity: "info"` reassurance without raising `highest_severity`, client-filterable via `min_risk_level`), and mandatory escalation for severe delayed non-IgE reactions (`SJS/TEN`, `DRESS`, `SCAR`).
  5. **CPIC Level A/B Pharmacogenomics (PGx)**: Open CPIC CSV/TSV importer + expanded Level A rules (`CYP2C19`, `SLCO1B1`, `CYP2C9`, `CYP2D6`, `HLA-B`) with shorthand phenotype normalization (`PM`/`IM`/`UM`/`PF`/`DF`).
- **Clinical Safety & Auditability**: Strictly PHI-free logging, non-silent `unmapped_inputs`, explicit **`unscreened_medications` + `coverage_summary`** (so `catalog_only` bulk drugs never masquerade as clinically verified safe), `highest_severity: "none"` on clean regimens, primary PubMed/DailyMed/CPIC citations, immutable `dataset_versions` snapshots, a pluggable **`RulePackLoader`** interface for commercial vendor packs (FDB / Medi-Span / DrugBank), and a **25-check ETL Clinical Verification Gate** blocking atomic promotion on any safety regression.
- **Global Bulk ETL & Interoperability**: O(1) streaming extractors (`pgx.CopyFrom` + JSONL reject quarantine + atomic leaf-to-root snapshot pruning) for **openFDA NDC & Drug Labels**, **FDA SRS UNII**, public non-restricted **RxNorm RRF**, **Health Canada DPD**, **UK NHS dm+d XML**, and **EU EMA**, plus read-only **HL7 FHIR R4 `MedicationKnowledge`** (`application/fhir+json`, `ETag`/`304`, `OperationOutcome`).

---

## Architecture

```mermaid
flowchart LR
    Client["API Client / EHR / CLI"] --> MW

    subgraph API["Go HTTP Service (cmd/api)"]
        MW["Middleware Chain:\nOTel Trace -> Metrics -> Recovery -> PHI-Safe Log\n-> SHA-256 Auth -> Atomic Redis Lua RateLimit"]
        REST["REST v1 (OpenAPI 3.1)\n/v1/drugs/{search,rxcui,id,products}\n/v1/substances, /v1/codes/resolve, /v1/datasets/current"]
        CDS["Stateless CDS Endpoints\n/v1/cds/regimen-review\n/v1/cds/{metrics,interactions,dosing,allergies,pgx}"]
        FHIR["HL7 FHIR R4 Adapter\n/fhir/r4/MedicationKnowledge/{id}"]
        DOCS["Public Ops & Docs\n/healthz, /readyz, /metrics, /docs, /openapi.yaml"]
        CACHE["In-Memory Immutable Rule Cache\n(Keyed by dataset_version_id)"]
        ENGINE["Pure-Go CDS Engines\n(Zero I/O, shopspring/decimal)"]
        MW --> REST
        MW --> CDS
        MW --> FHIR
        CDS --> CACHE
        CDS --> ENGINE
    end

    subgraph Data["Storage & Bulk ETL Layer"]
        PG[("PostgreSQL 16\nDeclarative SQL + GIN search_document + JSONB")]
        RD[("Redis 7\nAtomic Lua Rate Limit + Versioned Cache")]
        ETL["Streaming Bulk ETL (cmd/etl)\nopenFDA + UNII + RxNorm + CA DPD + UK dm+d + EU EMA\n-> pgx.CopyFrom -> 25-Check Gate -> Atomic Flip"]
    end

    REST --> PG
    REST --> RD
    CDS --> PG
    FHIR --> PG
    MW --> RD
    ETL --> PG
```

---

## API Surface

| Auth | Method & Path | Description |
| :--- | :--- | :--- |
| Public | `GET /healthz`, `GET /readyz`, `GET /metrics` | Liveness, Postgres+Redis readiness, Prometheus HTTP/CDS/dataset freshness gauges |
| Public | `GET /docs`, `GET /openapi.yaml` | Interactive Scalar OpenAPI 3.1 UI and raw spec |
| API Key | `GET /v1/datasets/current` | Active snapshot version, reconciliation & coverage manifest, provenance licenses (`ETag`/`304`) |
| API Key | `POST /v1/codes/resolve` | Batch resolve `RXNORM`, `NDC` (10→11-digit), `DIN`, `SNOMED_CT`, `UNII`, `ATC` |
| API Key | `GET /v1/drugs/search?q=&atc=&country=&route=` | Single-table GIN `search_document` FTS + `pg_trgm` fuzzy search |
| API Key | `GET /v1/drugs/rxcui/{rxcui}` | Stable clinical drug lookup by RxNorm SCD `RxCUI` across snapshot upgrades (`ETag`/`304`) |
| API Key | `GET /v1/drugs/{id}?include=ingredients,products,monograph&country=&products_limit=` | Canonical drug, M:N ingredients with `cds_coverage`, capped products & opt-in SPL monographs |
| API Key | `GET /v1/drugs/{id}/products?country=&limit=&offset=` | Paginated marketed products with batched `NDC`/`DIN`/`AMPP` packages |
| API Key | `GET /v1/substances/{id}` | Moiety identity, `cds_coverage`, salt links, classes, PK/CYP450 & clinical flags |
| API Key | `POST /v1/cds/metrics/calculate` | IBW, AdjBW, Mosteller BSA, Cockcroft-Gault CrCl, CKD-EPI 2021 |
| API Key | `POST /v1/cds/interactions/check` | Pairwise, class, CYP450, QTc, route-aware & multi-drug DDI engine |
| API Key | `POST /v1/cds/dosing/evaluate` | Renal tiers (eGFR/CrCl), weight targets, single/daily caps & AGS Beers flags |
| API Key | `POST /v1/cds/allergies/check` | Exact moiety, complete R1 side-chain cross-reactivity & SCAR escalation |
| API Key | `POST /v1/cds/pgx/check` | CPIC Level A/B gene-drug evaluator (`CYP2C19`, `SLCO1B1`, `CYP2C9`, `CYP2D6`, `HLA-B`) |
| API Key | `POST /v1/cds/regimen-review` | **Flagship** unified 5-engine Medication Regimen Review with `coverage_summary` |
| API Key | `GET /fhir/r4/MedicationKnowledge/{id}` | HL7 FHIR R4 read-only projection (`application/fhir+json`, `ETag`/`304`) |

---

## Measured Scale Benchmarks (`v2.0.0`)

Measured locally on an Intel Core i5-4310U (2.00 GHz) against the **full live US openFDA NDC catalog (`24,285` clinical drugs, `111,166` marketed products, `211,218` NDC packages)** in PostgreSQL 16 + Redis 7 with SHA-256 auth, atomic Redis Lua rate limiting, in-memory rule cache, Prometheus metrics, and OpenTelemetry tracing enabled:

| Benchmark | Measured Result (24,285 Drugs / 111,166 Products) | Target SLO |
| :--- | :--- | :--- |
| **Pure-Go 5-Engine CDS Core** (`BenchmarkReview_FullGeriatricRegimen`) | **74.3 µs/op** (~13,450 reviews/s/core, 5.9 KB, 133 allocs) | < 1 ms |
| `GET /v1/drugs/search?q=simvasttin` (`pg_trgm` fuzzy typo search, 24k drugs) | **p50: 24.83 ms · p95: 39.94 ms** | p95 < 50 ms |
| `GET /v1/drugs/rxcui/860975?include=ingredients,products` (Redis cached) | **p50: 7.73 ms · p95: 12.67 ms** | p95 < 50 ms |
| `GET /v1/drugs/{id}/products?limit=25` (batched packages) | **p50: 10.82 ms · p95: 19.65 ms** | p95 < 50 ms |
| `GET /fhir/r4/MedicationKnowledge/{id}` | **p50: 10.86 ms · p95: 22.17 ms** | p95 < 50 ms |
| `POST /v1/cds/regimen-review` (4-drug cross-border + allergy + PGx + renal, rule cache) | **p50: 25.35 ms · p95: 40.17 ms** | p95 < 100 ms |

Reproduce with `make bench` and `tests/load/regimen_review.js` (`k6`).

---

## Quick Start (< 60 Seconds)

```bash
# 1. Start PostgreSQL 16 (port 5439) and Redis 7 (port 6380)
make up

# 2. Apply embedded migrations & publish either the fast curated seed OR live US FDA bulk catalog:
make migrate
make seed                       # Fast 16-drug stress-test seed (25-check Verification Gate)
# OR:
make ingest-us-sample LIMIT=1000  # Downloads openFDA NDC bulk zip & ingests 1,000 live US drugs
# OR:
make refresh-us                   # Full ~139k-record live US openFDA NDC catalog + snapshot prune

# 3. Provision a developer API key (shown once; stored as SHA-256 hash)
export API_KEY=$(make create-key | tail -n 1)

# 4. Start the API server on http://localhost:8080
make run-api
```

Open interactive OpenAPI 3.1 docs at **`http://localhost:8080/docs`**, inspect dataset freshness metrics at **`http://localhost:8080/metrics`**, or test a cross-border Canadian `DIN` + US `RXNORM` regimen review from the terminal:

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

### Multi-Region & Global ETL CLI
```bash
go run ./cmd/etl ingest-global \
  --openfda-ndc data/raw/drug-ndc-0001-of-0001.json.zip \
  --unii data/raw/UNII_Records.zip \
  --labels data/raw/drug-label.json.zip \
  --rxnorm-dir data/raw/rxnorm \
  --canada-dpd-bulk data/raw/allfiles.zip \
  --nhs-dmd data/raw/nhs_dmd.zip \
  --ema-medicines data/raw/ema_medicines.csv \
  --cpic-table data/raw/cpic_guidelines.csv \
  --verify --publish
```

### Testing & Verification
```bash
make test              # Race-checked unit & pharmacist golden clinical tests
make test-integration  # End-to-end suite against live PostgreSQL 16 + Redis 7
make verify            # Standalone 25-check ETL Clinical Verification Gate
make prune             # Leaf-to-root snapshot pruning (keeps active + N-1 rollback snapshots)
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
- [ADR-008: Streaming Bulk ETL, Cross-Border Reconciliation & CDS Coverage Transparency](docs/adr/008-bulk-etl-and-coverage-transparency.md)
- [Full Master Blueprint](docs/architecture-blueprint.md)

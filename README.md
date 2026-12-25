<div align="center">

# RxGuard

### Drug Knowledge & Clinical Decision Support (CDS) API

Stateless, PHI-free Go API scaling from a fast local seed to **111k+ US & multi-region marketed drug products** with a pure-Go 6-engine Clinical Decision Support core.

<br/>

[![CI](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml/badge.svg)](https://github.com/Khatchi/RxGuard/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Khatchi/RxGuard?color=2ea44f)](https://github.com/Khatchi/RxGuard/releases/latest)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

<br/>

[Capabilities](#core-capabilities) &nbsp;·&nbsp;
[Architecture](#architecture) &nbsp;·&nbsp;
[API Surface](#api-surface) &nbsp;·&nbsp;
[Benchmarks](#measured-scale-benchmarks-v200) &nbsp;·&nbsp;
[Quick Start](#quick-start) &nbsp;·&nbsp;
[ADRs](#architecture-decision-records) &nbsp;·&nbsp;
[License](#license)

</div>

<br/>

> [!CAUTION]
> **Medical & Informational Disclaimer** — RxGuard is an open-source software engineering and reference Clinical Decision Support (CDS) project. It is **not** medical advice, is **not** intended for direct patient care, and is **not** an FDA-cleared medical device. Always verify clinical decisions against official prescribing information and licensed clinical judgment.

<br/>

## Core Capabilities

**RxGuard** pairs idiomatic **Go**, **PostgreSQL 16** (declarative SQL, zero PL/pgSQL), and **Redis 7** with clinical pharmacy rigor—covering US FDA, Health Canada, UK NHS, and EU EMA drug catalogs behind a deterministic, auditable API.

### 1. Canonical Multi-Region Drug Catalog

- **ISO IDMP / RxNorm Layered Model** — Accurately represents M:N combination products (e.g., Amoxicillin 875 mg / Clavulanate 125 mg), salt-vs-base Basis of Strength (Amlodipine besylate → base), `NUMERIC(14, 6)`-safe UCUM strengths, and modern FDA PLLR monographs.

- **Full-Scale Bulk ETL** — O(1)-memory streaming extractors (`pgx.CopyFrom`, JSONL reject quarantine, atomic leaf-to-root snapshot pruning) tested on the full **139,051-record US FDA NDC archive** (`24,285` clinical drugs, `111,166` products, `211,218` normalized 11-digit NDCs).

- **Cross-Border Reconciliation** — Unifies US (`openFDA NDC`, `FDA UNII`, `openFDA Labels`, public `RxNorm RRF`), Canada (`Health Canada DPD / DIN`), UK (`NHS dm+d / SNOMED_CT`), and EU (`EMA`) onto shared canonical concepts.

<br/>

### 2. Pure-Go 6-Engine Clinical Decision Support

All six engines are deterministic, zero-I/O, exact-decimal (`shopspring/decimal`), race-tested (`go test -race`), and backed by an in-memory per-version rule cache:

| Engine | Clinical Capabilities |
| :--- | :--- |
| **Clinical Metrics** | Devine IBW, Adjusted Body Weight (40% factor when ABW > 120% IBW), Mosteller BSA, Cockcroft-Gault CrCl (auto-selecting ABW/IBW/AdjBW with formula output), and race-free CKD-EPI 2021 eGFR |
| **Drug-Drug Interactions (DDI)** | Directional `precipitant`/`object` CYP450 pairs, ONC High-Priority DDIs, opioid+benzo boxed warning, anticoagulant+NSAID, QTc prolongation, route exclusions, and multi-drug patterns ("Triple Whammy") |
| **Renal, Weight & Geriatric Dosing** | eGFR vs. CrCl renal tier evaluation, weight-based mg/kg ranges, hard single/daily dose ceilings (incl. acetaminophen/gabapentin/DOACs), and AGS Beers Criteria 2023 precautions |
| **Beta-Lactam R1 Allergy** | Exact active-moiety matching (catches combinations), 2022 R1 side-chain cross-reactivity matrix (`negligible` returned as filterable `severity: "info"`), and mandatory escalation for SCAR (`SJS/TEN`, `DRESS`) |
| **CPIC Pharmacogenomics (PGx)** | Open CPIC Level A/B CSV/TSV importer + expanded rules (`CYP2C19`, `SLCO1B1`, `CYP2C9`, `CYP2D6`, `HLA-B`) with shorthand phenotype normalization (`PM`/`IM`/`UM`/`PF`/`DF`) |
| **Therapeutic Duplication** | Exact active-moiety overlap (catches combination products & salt forms with route-aware severity) + 12 high-risk outpatient therapeutic classes (dual RAAS, systemic NSAIDs, anticoagulants, statins, opioids, benzos, SSRIs, PPIs) |

<br/>

### 3. Clinical Safety, Coverage Transparency & Auditability

- **Stateless & PHI-Free** — Accepts de-identified clinical inputs only; structured JSON logs never record request or response bodies.

- **No Silent False Negatives** — Unknown codes are flagged in `unmapped_inputs`, and unscreened bulk substances (`cds_coverage: "catalog_only"`) are surfaced in `unscreened_medications` + `coverage_summary` with `incomplete_evaluation: true`.

- **Auditable Rules & Runtime Plugins** — Every alert cites primary evidence (PubMed, DailyMed, CPIC) and an immutable `X-Dataset-Version` snapshot. Layer private/commercial rule directories (`--extra-rules-dir`) or vendor-neutral JSON/YAML bundles (`--rule-bundle`, see [docs/rule-pack-format.md](docs/rule-pack-format.md)) at runtime with zero Go recompilation.

- **30-Check Clinical Verification Gate** — Automated pharmacist golden safety assertions run inside the staging transaction and block atomic snapshot publication on any regression.

<br/>

---

## Architecture

```mermaid
flowchart TD
    Client["API Client / EHR / CLI"] --> MW

    subgraph API["Go HTTP Service (cmd/api)"]
        MW["Middleware: OTel Trace · Prometheus · Recovery · PHI-Safe Log · SHA-256 Auth · Redis Lua RateLimit"]
        REST["REST v1 (OpenAPI 3.1)<br/>Drugs · Substances · Codes · Datasets"]
        CDS["Stateless CDS Endpoints<br/>Regimen Review · Metrics · DDI · Dosing · Allergy · PGx · Duplication"]
        FHIR["HL7 FHIR R4<br/>MedicationKnowledge"]
        DOCS["Public Ops & Docs<br/>/healthz · /readyz · /metrics · /docs"]
        CACHE["In-Memory Immutable Rule Cache<br/>(Keyed by dataset_version_id)"]
        ENGINE["Pure-Go 6-Engine CDS Core<br/>(Zero I/O · shopspring/decimal)"]

        MW --> REST
        MW --> CDS
        MW --> FHIR
        MW --> DOCS
        CDS --> CACHE
        CDS --> ENGINE
    end

    subgraph Data["Storage & Bulk ETL"]
        PG[("PostgreSQL 16<br/>Declarative SQL · GIN search_document · JSONB")]
        RD[("Redis 7<br/>Atomic Lua Rate Limit · Versioned Cache")]
        ETL["Streaming Bulk ETL (cmd/etl)<br/>openFDA · UNII · RxNorm · CA DPD · UK dm+d · EU EMA<br/>pgx.CopyFrom → 30-Check Gate → Atomic Flip"]
    end

    REST --> PG
    REST --> RD
    CDS --> PG
    FHIR --> PG
    MW --> RD
    ETL --> PG
```

<br/>

---

## API Surface

### Drug Catalog & Code Resolution

| Method & Endpoint | Auth | Description |
| :--- | :---: | :--- |
| `GET /v1/datasets/current` | API Key | Active snapshot version, coverage manifest & provenance (`ETag`/`304`) |
| `POST /v1/codes/resolve` | API Key | Batch resolve `RXNORM`, `NDC` (10→11-digit), `DIN`, `SNOMED_CT`, `UNII`, `ATC` |
| `GET /v1/drugs/search` | API Key | GIN `search_document` FTS + `pg_trgm` fuzzy search (`q`, `atc`, `country`, `route`) |
| `GET /v1/drugs/rxcui/{rxcui}` | API Key | Stable drug lookup by RxNorm SCD `RxCUI` across snapshots (`ETag`/`304`) |
| `GET /v1/drugs/{id}` | API Key | Canonical drug, ingredients with `cds_coverage`, capped products & opt-in monographs |
| `GET /v1/drugs/{id}/products` | API Key | Paginated marketed products with batched `NDC`/`DIN`/`AMPP` packages |
| `GET /v1/substances/{id}` | API Key | Active moiety identity, `cds_coverage`, salt links, classes & PK/CYP450 flags |

<br/>

### Clinical Decision Support (CDS)

| Method & Endpoint | Auth | Description |
| :--- | :---: | :--- |
| `POST /v1/cds/regimen-review` | API Key | **Flagship** unified 6-engine Medication Regimen Review with `coverage_summary` |
| `POST /v1/cds/metrics/calculate` | API Key | IBW, AdjBW, Mosteller BSA, Cockcroft-Gault CrCl & CKD-EPI 2021 eGFR |
| `POST /v1/cds/interactions/check` | API Key | Pairwise, class, CYP450, QTc, route-aware & multi-drug DDI evaluation |
| `POST /v1/cds/dosing/evaluate` | API Key | Renal tiers (eGFR/CrCl), weight targets, single/daily ceilings & AGS Beers flags |
| `POST /v1/cds/allergies/check` | API Key | Exact moiety, R1 side-chain cross-reactivity (`min_risk_level`) & SCAR escalation |
| `POST /v1/cds/pgx/check` | API Key | CPIC Level A/B gene-drug evaluator (`CYP2C19`, `SLCO1B1`, `CYP2C9`, `CYP2D6`, `HLA-B`) |
| `POST /v1/cds/duplications/check` | API Key | Exact active-moiety (incl. combinations) & route-aware therapeutic-class duplication |

<br/>

### Interoperability & Operations

| Method & Endpoint | Auth | Description |
| :--- | :---: | :--- |
| `GET /fhir/r4/MedicationKnowledge/{id}` | API Key | HL7 FHIR R4 read-only projection (`application/fhir+json`, `ETag`/`304`) |
| `GET /docs`, `GET /openapi.yaml` | Public | Interactive Scalar OpenAPI 3.1 UI and raw OpenAPI `2.1.0` specification |
| `GET /healthz`, `GET /readyz`, `GET /metrics` | Public | Liveness, Postgres+Redis readiness & Prometheus HTTP/CDS/dataset gauges |

<br/>

---

## Measured Scale Benchmarks (`v2.0.0`)

Measured locally on an Intel Core i5-4310U (2.00 GHz) against the **full live US openFDA NDC catalog** (`24,285` clinical drugs · `111,166` products · `211,218` NDC packages) in PostgreSQL 16 + Redis 7 with auth, Redis Lua rate limiting, rule cache, Prometheus metrics, and OpenTelemetry tracing enabled:

| Workload | Measured Result | Target SLO |
| :--- | :--- | :--- |
| **Pure-Go 5-Engine CDS Core** (`BenchmarkReview_FullGeriatricRegimen`) | **74.3 µs/op** (~13,450/s/core · 5.9 KB · 133 allocs) | < 1 ms |
| `GET /v1/drugs/search?q=simvasttin` (24k fuzzy typo search) | **p50 24.83 ms · p95 39.94 ms** | p95 < 50 ms |
| `GET /v1/drugs/rxcui/860975` (Redis cached, ingredients + products) | **p50 7.73 ms · p95 12.67 ms** | p95 < 50 ms |
| `GET /v1/drugs/{id}/products?limit=25` (batched packages) | **p50 10.82 ms · p95 19.65 ms** | p95 < 50 ms |
| `GET /fhir/r4/MedicationKnowledge/{id}` | **p50 10.86 ms · p95 22.17 ms** | p95 < 50 ms |
| `POST /v1/cds/regimen-review` (cross-border + allergy + PGx + renal) | **p50 25.35 ms · p95 40.17 ms** | p95 < 100 ms |

Reproduce locally with `make bench` and [tests/load/regimen_review.js](tests/load/regimen_review.js) (`k6`).

<br/>

---

## Quick Start

Run the full stack locally in under 60 seconds:

```bash
# 1. Start PostgreSQL 16 (port 5439) and Redis 7 (port 6380)
make up

# 2. Apply migrations & publish either the curated seed OR live US FDA bulk catalog
make migrate
make seed                         # Fast 16-drug stress-test seed (30-check gate)
# OR:
make ingest-us-sample LIMIT=1000  # Streams 1,000 live US drugs from openFDA NDC
# OR:
make refresh-us                   # Full ~139k-record live US FDA catalog + snapshot prune

# 3. Provision a developer API key (shown once; stored as SHA-256 hash)
export API_KEY=$(make create-key | tail -n 1)

# 4. Start the API server on http://localhost:8080
make run-api
```

Once running, open interactive OpenAPI 3.1 docs at **`http://localhost:8080/docs`** or inspect Prometheus metrics at **`http://localhost:8080/metrics`**. Multi-arch distroless container images (`linux/amd64`, `linux/arm64`) are also published automatically on each release tag at **`ghcr.io/khatchi/rxguard`**.

<br/>

<details>
<summary><strong>Example: Cross-Border Regimen Review (<code>curl</code>)</strong></summary>

<br/>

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

</details>

<details>
<summary><strong>Multi-Region & Global Bulk ETL CLI</strong></summary>

<br/>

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
  --extra-rules-dir /path/to/private_rules \
  --rule-bundle /path/to/vendor_bundle.json \
  --verify --publish
```

</details>

<details>
<summary><strong>Go Client SDK (<code>pkg/rxguard</code>) &amp; <code>rxguard</code> CLI</strong></summary>

<br/>

Install the zero-dependency Go SDK or standalone CLI binary:

```bash
go get github.com/Khatchi/rxguard/pkg/rxguard
go install github.com/Khatchi/rxguard/cmd/rxguard@latest
```

```bash
# 100% offline renal & anthropometric calculator (no server needed)
rxguard metrics --age 68 --sex female --weight 92 --height 162 --scr 1.6

# Save credentials & inspect live API (covers 100% of REST, CDS, and FHIR endpoints)
rxguard config set --url http://localhost:8080 --api-key "$API_KEY"
rxguard status
rxguard search simvasttin --country CA
rxguard drug 860975 --products
rxguard codes resolve --file formulary.csv --json

# Standalone CDS engines & CI/CD safety gate (exits 2 on threshold breach)
rxguard check duplications --med RXNORM:617296 --med UNII:804826J2HU
rxguard review --med DIN:02238682 --med RXNORM:198051 --gene CYP2C19:PM --fail-on contraindicated
```

</details>

<details>
<summary><strong>Testing, Verification & Maintenance Commands</strong></summary>

<br/>

```bash
make test              # Race-checked unit & pharmacist golden clinical tests
make test-integration  # End-to-end suite against live PostgreSQL 16 + Redis 7
make verify            # Standalone 30-check ETL Clinical Verification Gate
make list-keys         # Inspect API keys (prefix, owner, tier, status — never hashes)
make revoke-key PREFIX=<8hex>  # Immediately revoke an API key
make prune             # Atomic leaf-to-root snapshot pruning
make bench             # Pure-Go CDS engine benchmarks
make vet               # go vet + sqlc vet
```

</details>

<br/>

---

## Architecture Decision Records

| ADR | Decision |
| :--- | :--- |
| [ADR-001](docs/adr/001-postgres-and-redis-only.md) | PostgreSQL 16 + Redis 7 Only |
| [ADR-002](docs/adr/002-iso-idmp-rxnorm-domain-model.md) | ISO IDMP / RxNorm Layered Drug Model |
| [ADR-003](docs/adr/003-phi-free-and-transparent-cds.md) | Stateless PHI-Free Boundary & Transparent Rule-Based CDS |
| [ADR-004](docs/adr/004-declarative-sql-no-plpgsql.md) | Declarative PostgreSQL + Pure Go (Zero PL/pgSQL) |
| [ADR-005](docs/adr/005-pragmatic-ddd-layered-go.md) | Pragmatic DDD inside Clean Layering |
| [ADR-006](docs/adr/006-modern-idiomatic-go-stack.md) | Modern Idiomatic Go Stack |
| [ADR-007](docs/adr/007-clinical-rules-as-code.md) | Hybrid "Clinical Rules-as-Code" Engine |
| [ADR-008](docs/adr/008-bulk-etl-and-coverage-transparency.md) | Streaming Bulk ETL, Cross-Border Reconciliation & CDS Coverage Transparency |
| [Blueprint](docs/architecture-blueprint.md) | Full Master Architecture Blueprint |

<br/>

---

## License

Copyright © 2026 **Solomon Ngwu (Khatchi)**.

RxGuard is open-source software licensed under the **Apache License, Version 2.0**. You may freely use, modify, and distribute this software—including for commercial applications—in compliance with the license terms.

See [LICENSE](LICENSE) for the full canonical license text and [NOTICE](NOTICE) for project attribution and public regulatory data provenance notices.

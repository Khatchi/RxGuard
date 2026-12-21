# RxGuard — Drug Knowledge & Clinical Decision Support (CDS) API Blueprint

> **Project Name**: **RxGuard** (`rxguard`) | **Visibility**: Private during initial Phase 1 scaffolding → **Public** once Phase 1 is tested & CI-green (Apache-2.0 or MIT license + medical disclaimer)
> **Purpose**: Reference architecture, domain model, database schema, API contracts, clinical rules design, and phased implementation roadmap for a flagship Go backend portfolio project built by a pharmacist-backend engineer.

---

## 1. Executive Summary & Portfolio Positioning

### Vision
Build a **standards-compliant, stateless, PHI-free Drug Knowledge & Clinical Decision Support (CDS) API** in **Go 1.23+** backed by **PostgreSQL 16** and **Redis**. Rather than attempting an unmaintainable "global everything" mock (pricing + e-prescribing + 5 databases + ML), this project pairs **senior backend Go engineering** with **real clinical pharmacy rigor**.

### Target Positioning (85 / 15 Split)
* **85% Universal Backend Engineering Depth**: Clean Go architecture, contract-first OpenAPI 3.1, compile-time SQL (`sqlc` + `pgx/v5`), PostgreSQL query/index optimization (`pg_trgm`, `tsvector`, `JSONB`, recursive CTEs), idempotent high-throughput ETL (`pgx.CopyFrom` + atomic snapshot publishing), atomic Redis Lua rate limiting, OpenTelemetry/Prometheus observability, `testcontainers-go` integration tests, `k6` latency benchmarks, and Architecture Decision Records (ADRs).
* **15% High-Signal Health-Tech Differentiation**: ISO IDMP / RxNorm concept hierarchy, UCUM standardized units, FDA PLLR pregnancy/lactation modeling, exact decimal clinical calculators (Cockcroft-Gault ABW/IBW/AdjBW, CKD-EPI 2021, Mosteller BSA), directional CYP450 & multi-drug DDI evaluation, beta-lactam R1 side-chain allergy cross-reactivity, CPIC pharmacogenomics, non-silent `unmapped_inputs`, and a read-only **HL7 FHIR R4 `MedicationKnowledge`** adapter.

---

## 2. Architecture Decision Records (ADRs Summary)

| ADR | Decision | Rationale |
| :--- | :--- | :--- |
| **ADR-001** | **PostgreSQL 16 + Redis only** (no MongoDB, Elasticsearch, or Neo4j in v1) | Eliminates multi-datastore dual-write inconsistency and 5x ETL/ops overhead. Postgres `JSONB` + `pg_trgm`/`tsvector` GIN indexes + recursive CTEs easily serve 100k+ concepts at <20ms p95. OpenSearch is only justified if search traffic/fuzziness outgrows Postgres benchmarks. |
| **ADR-002** | **ISO IDMP / RxNorm Layered Model** (M:N ingredients, salt vs. base moiety, UCUM, PLLR) | Correctly models combination drugs (e.g., Amoxicillin/Clavulanate), salt-to-base Basis of Strength (e.g., Amlodipine besylate vs. base), standardized UCUM units, and modern FDA PLLR (replacing letter categories A/B/C/D/X abolished in 2015). |
| **ADR-003** | **Strictly Stateless & PHI-Free Boundary** | Never ingests, stores, or logs patient identity (name, DOB, MRN, SSN). Accepts anonymous clinical parameters (`age_years`, `weight_kg`, `scr_mg_dl`, `rxnorm` codes). Keeps the platform outside HIPAA/EPCS e-prescribing complexity and aligns CDS outputs with transparent, rule-based **FDA Non-Device CDS** principles (21st Century Cures Act §520(o)(1)(E)): always returning rationale, formulas, and primary citations. |
| **ADR-004** | **Declarative PostgreSQL + Pure Go (Zero PL/pgSQL)** | All clinical & workflow logic stays in pure, unit-testable, OTel-traced Go. Postgres handles data integrity declaratively via partial unique indexes (`WHERE is_active = true`), `GENERATED ALWAYS AS (...) STORED` `tsvector` columns, `CHECK` constraints, and recursive CTEs. |
| **ADR-005** | **Pragmatic DDD inside Handler → Service → Repository Layering** | Simple Handler → App Service → Repository layering for read-heavy catalog/search/code endpoints; **Pragmatic DDD** (Bounded Contexts, Ubiquitous Language, immutable Value Objects like `UCUMQuantity`/`NDC`/`Severity`, and pure I/O-free Domain Services) for the complex CDS engines. Small consumer-owned Go interfaces instead of monolithic repository interfaces. |
| **ADR-006** | **Modern Idiomatic Go Stack** (`chi`, `oapi-codegen`, `pgx/v5` + `sqlc`, `shopspring/decimal`, `slog`, OTel) | Standard `net/http` (`chi`) avoids Fiber/`fasthttp` middleware incompatibilities and zero-copy memory traps; `pgx/v5` + `sqlc` replaces deprecated `lib/pq` and runtime-reflection `sqlx`, eliminating SQL injection; `shopspring/decimal` eliminates floating-point rounding bugs in clinical calculations. |
| **ADR-007** | **Hybrid "Clinical Rules-as-Code" Engine** | Automated ingestion of public terminology/product/PK metadata paired with Git-versioned, JSON-Schema-validated pharmacist-curated YAML rules (each with primary citations). Legally clean (no paid FDB/Medi-Span/DrugBank license trap; no reliance on the retired NIH RxNav Interaction API). |

---

## 3. System Architecture & Domain Diagrams

### 3.1 Runtime Request Flow

```mermaid
flowchart LR
    Client["API Client / EHR / CLI"] --> MW

    subgraph API["Go HTTP Service (cmd/api)"]
        MW["Middleware Chain:\n1. OTel Trace & RequestID\n2. Panic Recovery\n3. PHI-Safe Access Log\n4. API Key Auth (SHA-256)\n5. Atomic Redis Rate Limit\n6. Dataset Version Header"]
        REST["REST v1 Handlers\n/v1/drugs, /v1/substances,\n/v1/codes/resolve, /v1/reference"]
        CDS["Stateless CDS Handlers\n/v1/cds/regimen-review\n/v1/cds/interactions/check\n/v1/cds/dosing/evaluate\n/v1/cds/allergies/check"]
        FHIR["FHIR R4 Adapter\n/fhir/r4/MedicationKnowledge"]
        ENGINE["Pure Go CDS Domain Engine\n(Zero I/O, Decimal Math,\n100% Unit Tested)"]
        MW --> REST
        MW --> CDS
        MW --> FHIR
        CDS --> ENGINE
    end

    subgraph Data["Storage Layer"]
        PG[("PostgreSQL 16\nDeclarative Schema\npg_trgm + tsvector + JSONB")]
        RD[("Redis 7\nLua Rate Limiter\nVersion-Keyed Cache")]
    end

    REST --> PG
    REST --> RD
    CDS --> PG
    FHIR --> PG
    MW --> RD
```

### 3.2 Canonical Domain Model (ISO IDMP / RxNorm Inspired)

```mermaid
erDiagram
    SUBSTANCE ||--o{ CLINICAL_DRUG_INGREDIENT : "active ingredient / moiety"
    SUBSTANCE ||--o{ SUBSTANCE_CLASS : "belongs to"
    PHARM_CLASS ||--o{ SUBSTANCE_CLASS : "groups"
    CLINICAL_DRUG ||--o{ CLINICAL_DRUG_INGREDIENT : "contains (M:N)"
    CLINICAL_DRUG ||--o{ PRODUCT : "marketed as"
    PRODUCT ||--o{ PRODUCT_PACKAGE : "packaged as (NDC/DIN/GTIN)"
    CLINICAL_DRUG ||--o{ EXTERNAL_CODE : "crosswalked (RxCUI/ATC/SNOMED)"
    SUBSTANCE ||--o{ INTERACTION_RULE : "precipitant / object"
    PHARM_CLASS ||--o{ INTERACTION_RULE : "class-level DDI"
    SUBSTANCE ||--o{ DOSING_RULE : "structured dosing"
    DATASET_VERSION ||--o{ SUBSTANCE : "versioned snapshot"
```

### 3.3 Idempotent ETL & Clinical Verification Gate (`cmd/etl`)

```mermaid
sequenceDiagram
    participant CLI as cmd/etl
    participant SRC as Public Sources & YAML Rules
    participant PG as PostgreSQL 16
    participant RD as Redis Cache

    CLI->>PG: INSERT dataset_versions (status='staging', is_active=false)
    CLI->>SRC: Fetch/Read checksummed OpenFDA, RxNorm public, WHO ATC, PubChem, CPIC, YAML rules
    CLI->>PG: pgx.CopyFrom into version-scoped tables (batched)
    CLI->>CLI: Canonicalize UNII/RxCUI, parse UCUM strengths, JSON-Schema validate YAML rules
    CLI->>PG: Run Clinical Verification Gate (Golden Clinical Safety Assertions)
    alt Verification Fails
        CLI->>PG: Keep status='staging' (Active production dataset untouched!)
    else Verification Passes
        CLI->>PG: BEGIN TX: old active -> archived, new -> active (status='active', is_active=true); COMMIT
        CLI->>RD: Update active dataset_version pointer (old version keys expire cleanly)
    end
```

---

## 4. Repository Layout

```text
rxguard/                        # github.com/<your-handle>/rxguard
├── cmd/
│   ├── api/                    # HTTP server (graceful shutdown, OTel, health/readiness)
│   └── etl/                    # Snapshot ETL CLI (extract, stage, canonicalize, verify, publish)
├── api/
│   └── openapi.yaml            # Contract-first OpenAPI 3.1 specification
├── internal/
│   ├── domain/
│   │   ├── terminology/        # Value Objects: UCUMQuantity, NDC, ExternalCode, Substance, ClinicalDrug
│   │   ├── cds/                # Pure deterministic clinical engines (ZERO I/O!)
│   │   │   ├── metrics/        # IBW (Devine), AdjBW, Mosteller BSA, Cockcroft-Gault CrCl, CKD-EPI 2021
│   │   │   ├── ddi/            # Ingredient, class, CYP450, route/dose, multi-drug DDI engine
│   │   │   ├── dosing/         # Renal/hepatic/pediatric/weight-basis dosing + max-dose guardrails
│   │   │   ├── allergy/        # Exact moiety, class, and beta-lactam R1 side-chain cross-reactivity
│   │   │   ├── pgx/            # CPIC Level A gene-drug phenotype evaluator
│   │   │   └── regimen/        # Unified Medication Regimen Review orchestrator
│   │   └── provenance/         # DatasetVersion, Citation, Audit metadata
│   ├── app/                    # Application services (orchestration, consumer-owned repo interfaces, cache)
│   ├── infra/
│   │   ├── postgres/           # pgx/v5 pool, sqlc generated code, queries/*.sql
│   │   ├── redis/              # Atomic Lua rate limiter + dataset-version-keyed JSON cache
│   │   └── observability/      # slog (PHI-safe), OpenTelemetry traces, Prometheus metrics
│   ├── transport/
│   │   └── http/               # chi router, oapi-codegen handlers, RFC 9457 errors, auth, ETag, FHIR R4 adapter
│   └── etl/
│       ├── sources/            # OpenFDA, DailyMed SPL, RxNorm public, WHO ATC, PubChem, CPIC, Health Canada DPD, YAML rules
│       ├── canonicalize/       # UNII/RxCUI linker, UCUM parser, NDC 10->11 normalizer, deduplicator
│       └── verify/             # Automated clinical verification gate before snapshot promotion
├── data/
│   ├── seed/                   # Fast local dev seed (~100 high-impact real drugs for <30s boot)
│   └── clinical_rules/         # Git-versioned, JSON-Schema-validated YAML rules w/ citations
│       ├── schema/             # JSON Schemas for ddi, dosing, allergy, pgx
│       ├── ddi/
│       ├── dosing/
│       ├── allergy/
│       └── pgx/
├── docs/
│   └── adr/                    # Architecture Decision Records (ADR-001 through ADR-007)
├── migrations/                 # goose / golang-migrate declarative SQL migrations
├── deployments/                # Multi-stage distroless Dockerfile, docker-compose.yml
├── sqlc.yaml
├── .golangci.yml
└── tests/
    ├── integration/            # testcontainers-go (PostgreSQL 16 + Redis 7)
    ├── clinical/               # Pharmacist-authored golden clinical scenarios
    └── load/                   # k6 load-test scripts & published benchmark results
```

---

## 5. Declarative PostgreSQL 16 Schema (`migrations/00001_initial_schema.sql`)

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gin;

-- 1. Dataset Versioning & Provenance (Atomic Snapshot Control)
CREATE TABLE dataset_versions (
    version_id      TEXT PRIMARY KEY,                -- e.g. '2026.12.21-001'
    status          TEXT NOT NULL CHECK (status IN ('staging', 'verified', 'active', 'archived')),
    is_active       BOOLEAN NOT NULL DEFAULT FALSE,
    manifest        JSONB NOT NULL DEFAULT '{}'::jsonb, -- source checksums, record counts, rule git SHA
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at    TIMESTAMPTZ
);

-- Declarative guarantee: at most ONE active dataset version at any instant (zero PL/pgSQL)
CREATE UNIQUE INDEX idx_dataset_versions_single_active
    ON dataset_versions (is_active)
    WHERE is_active = TRUE;

CREATE TABLE provenance_sources (
    source_id       TEXT PRIMARY KEY,                -- 'RXNORM', 'OPENFDA_NDC', 'DAILYMED_SPL', 'WHO_ATC', 'PUBCHEM', 'CPIC', 'HEALTH_CANADA_DPD', 'CURATED_RULES'
    name            TEXT NOT NULL,
    authority       TEXT NOT NULL,
    license_type    TEXT NOT NULL,
    homepage_url    TEXT NOT NULL
);

-- 2. Substances (Active Ingredients / Chemical & Biological Moieties)
CREATE TABLE substances (
    substance_id        UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    unii                TEXT,                        -- FDA UNII (canonical substance key when present)
    cas_number          TEXT,
    inchikey            TEXT,
    inn_name            TEXT NOT NULL,               -- International Nonproprietary Name / preferred generic
    display_name        TEXT NOT NULL,
    substance_type      TEXT NOT NULL CHECK (substance_type IN ('moiety', 'salt', 'ester', 'biologic', 'combination_component')),
    parent_moiety_id    UUID REFERENCES substances(substance_id), -- e.g. amlodipine besylate -> amlodipine
    molecular_formula   TEXT,
    molecular_weight    NUMERIC(12, 4),
    pk_profile          JSONB NOT NULL DEFAULT '{}'::jsonb, -- CYP450/P-gp substrate, inhibitor, inducer roles, half-life, renal excretion %
    clinical_flags      JSONB NOT NULL DEFAULT '{}'::jsonb, -- qt_risk, serotonergic_risk, anticholinergic_score, narrow_therapeutic_index, high_alert
    provenance          JSONB NOT NULL DEFAULT '{}'::jsonb,
    search_vector       TSVECTOR GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(inn_name, '')), 'A') ||
        setweight(to_tsvector('english', coalesce(display_name, '')), 'A') ||
        setweight(to_tsvector('english', coalesce(unii, '')), 'B')
    ) STORED,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (dataset_version_id, unii)
);

CREATE INDEX idx_substances_search_fts  ON substances USING GIN (search_vector);
CREATE INDEX idx_substances_name_trgm   ON substances USING GIN (inn_name gin_trgm_ops);
CREATE INDEX idx_substances_version     ON substances (dataset_version_id);

-- 3. Pharmacologic & Structural Classes (WHO ATC, FDA EPC, MoA, R1 Side-Chain Groups)
CREATE TABLE pharm_classes (
    class_id            UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    system              TEXT NOT NULL CHECK (system IN ('WHO_ATC', 'FDA_EPC', 'FDA_MOA', 'CHEMICAL_STRUCT', 'R1_SIDE_CHAIN', 'ALLERGEN_GROUP')),
    code                TEXT NOT NULL,               -- e.g. 'C09AA', 'N06AB', 'R1_AMINO_PENICILLIN'
    name                TEXT NOT NULL,
    parent_class_id     UUID REFERENCES pharm_classes(class_id),
    UNIQUE (dataset_version_id, system, code)
);

CREATE TABLE substance_classes (
    substance_id        UUID NOT NULL REFERENCES substances(substance_id) ON DELETE CASCADE,
    class_id            UUID NOT NULL REFERENCES pharm_classes(class_id) ON DELETE CASCADE,
    PRIMARY KEY (substance_id, class_id)
);

CREATE INDEX idx_substance_classes_class ON substance_classes (class_id);

-- 4. Clinical Drugs (RxNorm SCD Level — Supports Combination Drugs & Basis of Strength)
CREATE TABLE clinical_drugs (
    clinical_drug_id    UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    rxcui               TEXT,                        -- Canonical RxNorm SCD/SCDF/GPCK code
    canonical_name      TEXT NOT NULL,               -- e.g. 'amoxicillin 875 mg / clavulanate 125 mg Oral Tablet'
    dosage_form         TEXT NOT NULL,               -- e.g. 'Oral Tablet', 'Extended Release Oral Tablet'
    route               TEXT NOT NULL,               -- e.g. 'ORAL', 'INTRAVENOUS', 'TOPICAL', 'OPHTHALMIC'
    is_combination      BOOLEAN NOT NULL DEFAULT FALSE,
    provenance          JSONB NOT NULL DEFAULT '{}'::jsonb,
    search_vector       TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('english', coalesce(canonical_name, '') || ' ' || coalesce(dosage_form, '') || ' ' || coalesce(route, ''))
    ) STORED,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (dataset_version_id, rxcui)
);

CREATE INDEX idx_clinical_drugs_fts   ON clinical_drugs USING GIN (search_vector);
CREATE INDEX idx_clinical_drugs_trgm  ON clinical_drugs USING GIN (canonical_name gin_trgm_ops);

CREATE TABLE clinical_drug_ingredients (
    clinical_drug_id                UUID NOT NULL REFERENCES clinical_drugs(clinical_drug_id) ON DELETE CASCADE,
    substance_id                    UUID NOT NULL REFERENCES substances(substance_id),
    basis_of_strength_substance_id  UUID REFERENCES substances(substance_id),
    numerator_value                 NUMERIC(14, 6) NOT NULL CHECK (numerator_value > 0),
    numerator_ucum                  TEXT NOT NULL,   -- UCUM code: 'mg', 'ug', 'U', '[IU]', '%'
    denominator_value               NUMERIC(14, 6) NOT NULL DEFAULT 1 CHECK (denominator_value > 0),
    denominator_ucum                TEXT NOT NULL DEFAULT '1', -- '1' (per unit), 'mL', 'g', 'h'
    PRIMARY KEY (clinical_drug_id, substance_id)
);

CREATE INDEX idx_cdi_substance ON clinical_drug_ingredients (substance_id);

-- 5. Marketed Products & Packages (Multi-Region Ready: US NDC, Canada DIN, etc.)
CREATE TABLE products (
    product_id          UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    clinical_drug_id    UUID NOT NULL REFERENCES clinical_drugs(clinical_drug_id) ON DELETE CASCADE,
    country_code        CHAR(2) NOT NULL,            -- ISO 3166-1 alpha-2 ('US', 'CA', 'GB')
    brand_name          TEXT NOT NULL,
    is_generic          BOOLEAN NOT NULL DEFAULT FALSE,
    manufacturer_name   TEXT,
    regulatory_agency   TEXT NOT NULL,               -- 'FDA', 'HEALTH_CANADA', 'MHRA'
    marketing_status    TEXT NOT NULL CHECK (marketing_status IN ('active', 'discontinued', 'withdrawn', 'tentative')),
    approval_number     TEXT,                        -- NDA/ANDA/BLA/DIN
    approval_date       DATE,
    imprint_data        JSONB NOT NULL DEFAULT '{}'::jsonb, -- color, shape, score, imprint text
    monograph_sections  JSONB NOT NULL DEFAULT '{}'::jsonb, -- keyed by SPL LOINC: boxed_warning, indications, pllr_pregnancy, pllr_lactation, contraindications
    provenance          JSONB NOT NULL DEFAULT '{}'::jsonb,
    search_vector       TSVECTOR GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(brand_name, '')), 'A') ||
        setweight(to_tsvector('english', coalesce(manufacturer_name, '')), 'C')
    ) STORED
);

CREATE INDEX idx_products_clinical_country ON products (clinical_drug_id, country_code);
CREATE INDEX idx_products_brand_trgm       ON products USING GIN (brand_name gin_trgm_ops);
CREATE INDEX idx_products_fts              ON products USING GIN (search_vector);

CREATE TABLE product_packages (
    package_id          UUID PRIMARY KEY,
    product_id          UUID NOT NULL REFERENCES products(product_id) ON DELETE CASCADE,
    code_system         TEXT NOT NULL CHECK (code_system IN ('NDC', 'DIN', 'GTIN', 'AMPP')),
    package_code        TEXT NOT NULL,               -- normalized e.g. 11-digit NDC or 8-digit DIN
    raw_code            TEXT NOT NULL,               -- original hyphenated NDC
    package_description TEXT,
    UNIQUE (product_id, code_system, package_code)
);

-- 6. Unified Code Crosswalk (Fast /v1/codes/resolve Lookup)
CREATE TABLE external_codes (
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    code_system         TEXT NOT NULL CHECK (code_system IN ('RXNORM', 'UNII', 'NDC', 'DIN', 'ATC', 'GTIN', 'SNOMED_CT', 'DAILYMED_SETID')),
    code_value          TEXT NOT NULL,
    entity_type         TEXT NOT NULL CHECK (entity_type IN ('substance', 'clinical_drug', 'product', 'package')),
    entity_id           UUID NOT NULL,
    is_primary          BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (dataset_version_id, code_system, code_value, entity_type, entity_id)
);

CREATE INDEX idx_external_codes_lookup ON external_codes (dataset_version_id, code_system, code_value);

-- 7. Compiled Clinical Rules (Loaded & Validated from Versioned YAML Rules)
CREATE TABLE interaction_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    rule_kind           TEXT NOT NULL CHECK (rule_kind IN ('pair', 'class_pair', 'cyp_mechanism', 'multi_drug')),
    severity            TEXT NOT NULL CHECK (severity IN ('contraindicated', 'major', 'moderate', 'minor')),
    evidence_level      TEXT NOT NULL CHECK (evidence_level IN ('established', 'probable', 'suspected', 'theoretical')),
    mechanism_category  TEXT NOT NULL,               -- 'PK_CYP3A4_INHIBITION', 'PD_QT_PROLONGATION', 'PD_NEPHROTOXICITY_TRIPLE_WHAMMY'
    directionality      TEXT NOT NULL CHECK (directionality IN ('directed', 'symmetric', 'group')),
    match_spec          JSONB NOT NULL,              -- precipitant/object substance UNIIs or class codes, route_scope, dose_thresholds
    clinical_effects    TEXT NOT NULL,
    management          TEXT NOT NULL,
    citations           JSONB NOT NULL,              -- [{source, title, url, pmid}]
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE dosing_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    substance_id        UUID NOT NULL REFERENCES substances(substance_id) ON DELETE CASCADE,
    population          TEXT NOT NULL CHECK (population IN ('adult', 'pediatric', 'geriatric', 'neonatal')),
    indication_code     TEXT,                        -- ICD-10-CM / SNOMED
    indication_label    TEXT NOT NULL,
    route               TEXT NOT NULL,
    rule_spec           JSONB NOT NULL,              -- weight_basis, renal_metric, crcl/egfr tiers, hepatic tiers, min/max single & daily caps (UCUM)
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE allergy_cross_reactivity_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    allergen_group_code TEXT NOT NULL,
    target_group_code   TEXT NOT NULL,
    mechanism           TEXT NOT NULL,               -- 'EXACT_INGREDIENT', 'R1_SIDE_CHAIN', 'CLASS_SHARED_CORE'
    risk_level          TEXT NOT NULL CHECK (risk_level IN ('high', 'moderate', 'low', 'negligible')),
    guidance            TEXT NOT NULL,
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE pgx_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    gene                TEXT NOT NULL,               -- 'CYP2C19', 'CYP2D6', 'SLCO1B1', 'VKORC1', 'CYP2C9'
    phenotype           TEXT NOT NULL,               -- 'Poor Metabolizer', 'Ultrarapid Metabolizer', 'Decreased Function'
    substance_id        UUID NOT NULL REFERENCES substances(substance_id) ON DELETE CASCADE,
    cpic_level          TEXT NOT NULL CHECK (cpic_level IN ('A', 'B', 'C', 'D')),
    recommendation      TEXT NOT NULL,
    implications        TEXT NOT NULL,
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

-- 8. API Key Authentication (Hashed, Never Plaintext)
CREATE TABLE api_keys (
    key_id              UUID PRIMARY KEY,
    key_prefix          TEXT NOT NULL UNIQUE,        -- e.g. 'rxg_live_a1b2c3d4'
    key_hash            BYTEA NOT NULL,              -- SHA-256 of full secret key
    owner_name          TEXT NOT NULL,
    tier                TEXT NOT NULL CHECK (tier IN ('free', 'developer', 'enterprise')),
    is_active           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at          TIMESTAMPTZ
);
```

---

## 6. Clinical Rules-as-Code YAML Examples

### 6.1 Directional CYP450 & Multi-Drug DDI Rules
```yaml
schema_version: "1.0"
rules:
  - rule_id: "DDI-CYP3A4-CLARITHROMYCIN-SIMVASTATIN"
    rule_kind: "pair"
    severity: "contraindicated"
    evidence_level: "established"
    mechanism_category: "PK_CYP3A4_INHIBITION"
    directionality: "directed"
    match_spec:
      precipitant:
        type: "substance_unii"
        values: ["H1250JIK0A"] # Clarithromycin
        routes: ["ORAL", "INTRAVENOUS"]
      object:
        type: "substance_unii"
        values: ["AGG2FN16EV"] # Simvastatin
        routes: ["ORAL"]
    clinical_effects: >
      Strong CYP3A4 and OATP1B1 inhibition by clarithromycin markedly increases simvastatin
      systemic exposure (>10-fold AUC), causing high risk of myopathy and rhabdomyolysis.
    management: >
      Concomitant use is contraindicated. Suspend simvastatin during clarithromycin therapy,
      or use a non-CYP3A4 macrolide (e.g., azithromycin) or non-CYP3A4 statin (e.g., pravastatin, rosuvastatin).
    citations:
      - source: "FDA DailyMed SPL"
        title: "Simvastatin Prescribing Information"
        url: "https://dailymed.nlm.nih.gov/"

  - rule_id: "DDI-MULTI-TRIPLE-WHAMMY"
    rule_kind: "multi_drug"
    severity: "major"
    evidence_level: "established"
    mechanism_category: "PD_NEPHROTOXICITY_TRIPLE_WHAMMY"
    directionality: "group"
    match_spec:
      required_groups:
        - label: "NSAID (Systemic)"
          type: "class_atc_prefix"
          values: ["M01A"]
          exclude_routes: ["TOPICAL", "OPHTHALMIC"]
        - label: "ACE Inhibitor or ARB"
          type: "class_atc_prefix"
          values: ["C09A", "C09B", "C09C", "C09D"]
        - label: "Diuretic"
          type: "class_atc_prefix"
          values: ["C03"]
    clinical_effects: >
      Concurrent afferent arteriolar vasoconstriction (NSAID), efferent arteriolar dilation
      (ACEi/ARB), and volume depletion (diuretic) sharply increase risk of acute kidney injury (AKI).
    management: >
      Avoid systemic NSAIDs in patients receiving both an ACEi/ARB and a diuretic; consider
      acetaminophen or topical NSAIDs. If unavoidable, monitor SCr, eGFR, and potassium closely.
    citations:
      - source: "BMJ"
        title: "Concurrent use of diuretics, ACE inhibitors, ARBs and NSAIDs and risk of AKI"
        pmid: "23299844"
```

### 6.2 Renal / Weight-Based Dosing Rule
```yaml
schema_version: "1.0"
rules:
  - rule_id: "DOSE-METFORMIN-ADULT-T2DM"
    substance_unii: "9100L32L2N" # Metformin
    population: "adult"
    indication_code: "E11"
    indication_label: "Type 2 Diabetes Mellitus"
    route: "ORAL"
    rule_spec:
      weight_basis: "FIXED"
      renal_metric: "EGFR"
      max_daily_dose: { value: "2550", ucum: "mg" }
      max_daily_dose_er: { value: "2000", ucum: "mg" }
      renal_tiers:
        - egfr_lt: "30"
          action: "contraindicated"
          guidance: "Contraindicated when eGFR < 30 mL/min/1.73m2 due to lactic acidosis risk."
        - egfr_gte: "30"
          egfr_lt: "45"
          action: "adjust_and_caution"
          max_daily_dose: { value: "1000", ucum: "mg" }
          guidance: "Initiation not recommended; if already on therapy, assess benefit/risk and cap at 1000 mg/day with frequent renal monitoring."
        - egfr_gte: "45"
          action: "standard"
          guidance: "Standard dosing up to max daily dose; monitor eGFR annually (or q3-6m if 45-59)."
    citations:
      - source: "FDA DailyMed SPL"
        title: "Metformin Hydrochloride Prescribing Information"
```

### 6.3 Beta-Lactam R1 Side-Chain Allergy Cross-Reactivity Rule
```yaml
schema_version: "1.0"
rules:
  - rule_id: "ALLERGY-BLACTAM-R1-AMINOPENICILLIN-CEPHALEXIN"
    allergen_group_code: "R1_AMINO_PENICILLIN" # Amoxicillin, Ampicillin
    target_group_code: "R1_AMINO_CEPHALOSPORIN_1G" # Cephalexin, Cefadroxil
    mechanism: "R1_SIDE_CHAIN"
    risk_level: "high"
    guidance: >
      Shared/identical R1 side chain confers significant IgE-mediated cross-reactivity risk.
      Avoid in patients with immediate/anaphylactic amoxicillin or ampicillin allergy; consider
      cefazolin (distinct R1 side chain) if clinically appropriate.
    citations:
      - source: "J Allergy Clin Immunol Pract"
        title: "Drug Allergy: A 2022 Practice Parameter Update"
        pmid: "36122838"
```

---

## 7. Contract-First OpenAPI 3.1 Endpoints & Standards

### 7.1 Endpoint Inventory

| Group | Method & Path | Purpose & Key Features |
| :--- | :--- | :--- |
| **Terminology & Search** | `POST /v1/codes/resolve` | Batch resolve up to 100 codes (`NDC`, `RXNORM`, `UNII`, `DIN`, `ATC`, `GTIN`); returns explicit `unmapped[]`. |
| | `GET /v1/drugs/search` | Hybrid `tsvector` + `pg_trgm` fuzzy search (`?q=&atc=&country=&route=&cursor=&limit=`), strict sort allowlist, `ETag`. |
| | `GET /v1/drugs/{id}` | Clinical drug details (`?include=ingredients,products,monograph&country=US`), `ETag` + `X-Dataset-Version`. |
| | `GET /v1/substances/{id}` | Substance/moiety identity, salt links, pharmacologic classes, PK/CYP450 profile, clinical flags. |
| | `GET /v1/reference/atc/{code}` | Recursive WHO ATC hierarchy lookup. |
| | `GET /v1/datasets/current` | Active dataset snapshot version, published timestamp, source manifest & license attribution. |
| **Stateless CDS** | `POST /v1/cds/regimen-review` | **Flagship**: unified DDI + Renal/Weight Dosing + Allergy + CPIC PGx review for a medication list + anonymous patient metrics. |
| | `POST /v1/cds/interactions/check` | Pairwise, class-level, CYP450, and multi-drug DDI check (bounded max 50 drugs). |
| | `POST /v1/cds/dosing/evaluate` | Patient-parameterized dosing evaluation showing exact CrCl/eGFR/IBW/AdjBW formulas used. |
| | `POST /v1/cds/allergies/check` | Exact moiety, class, and R1 side-chain allergy cross-reactivity check. |
| **Interoperability** | `GET /fhir/r4/MedicationKnowledge/{id}` | HL7 FHIR R4 read-only projection (`application/fhir+json`). |
| **Operations** | `GET /healthz`, `GET /readyz`, `GET /metrics` | Liveness, Postgres+Redis readiness, Prometheus metrics (excluded from auth/rate-limit). |

### 7.2 Flagship `POST /v1/cds/regimen-review` Payload Contract

```json
// Request (Strictly PHI-Free)
{
  "medications": [
    { "system": "RXNORM", "code": "312961", "dose": { "value": "40", "ucum": "mg", "frequency": "QD" } },
    { "system": "RXNORM", "code": "197517" },
    { "system": "NDC", "code": "99999-999-99" }
  ],
  "allergies": [
    { "system": "UNII", "code": "804826J2HU", "reaction_type": "ige_anaphylaxis" }
  ],
  "patient": {
    "age_years": 68,
    "sex": "female",
    "weight_kg": "92.0",
    "height_cm": "162.0",
    "serum_creatinine_mg_dl": "1.6",
    "genotypes": [
      { "gene": "CYP2C19", "phenotype": "Poor Metabolizer" }
    ]
  }
}
```

```json
// Response (Transparent, Cited, Non-Silent)
{
  "dataset_version": "2026.12.21-001",
  "evaluated_at": "2026-12-21T10:30:00Z",
  "incomplete_evaluation": true,
  "unmapped_inputs": [
    { "field": "medications[2]", "system": "NDC", "code": "99999-999-99", "reason": "code_not_found" }
  ],
  "patient_metrics": {
    "abw_kg": "92.0",
    "ibw_kg": "54.2",
    "adjbw_kg": "69.3",
    "bsa_m2": "1.97",
    "crcl_ml_min": { "value": "37.8", "formula": "Cockcroft-Gault (AdjBW used: ABW > 120% IBW)" },
    "egfr_ml_min_1_73m2": { "value": "34.1", "formula": "CKD-EPI 2021 (Race-Free)" }
  },
  "summary": {
    "highest_severity": "contraindicated",
    "interaction_count": 1,
    "dosing_alert_count": 1,
    "allergy_alert_count": 0,
    "pgx_alert_count": 0
  },
  "interactions": [],
  "dosing_alerts": [],
  "allergy_alerts": [],
  "pgx_alerts": [],
  "disclaimer": "Informational clinical decision support only; verify against current prescribing information and clinical judgment."
}
```

### 7.3 Error Format (RFC 9457 Problem Details — `application/problem+json`)
```json
{
  "type": "https://api.example.org/problems/invalid-parameter",
  "title": "Invalid Clinical Parameter",
  "status": 422,
  "detail": "serum_creatinine_mg_dl must be greater than 0",
  "instance": "/v1/cds/regimen-review",
  "request_id": "01J...",
  "dataset_version": "2026.12.21-001"
}
```

---

## 8. Authoritative Open Data Sources & Licensing Notes

| Source | Phase | Data Extracted | Licensing / Gotchas |
| :--- | :--- | :--- | :--- |
| **OpenFDA (NDC + Labels)** | Phase 1 | US marketed products, NDCs, package sizes, boxed warnings, PLLR sections, pharmacologic classes (`EPC`/`MoA`). | Public domain (CC0 / US Gov). Free API key increases rate limits. |
| **RxNorm (NLM)** | Phase 1 | Canonical `IN`/`PIN`/`MIN`/`SCD`/`SBD` concepts & NDC crosswalks. | **Important**: Filter to non-restricted/public SABs (`RXNORM`, `MTHSPL`, `ATC`); do **not** redistribute proprietary SABs (FDB/Multum). Note: NIH retired the RxNav Interaction API in Jan 2024. |
| **DailyMed SPL** | Phase 1 | Structured Product Labeling XML sections (LOINC-coded), pill imprint metadata. | Public domain (US Gov). |
| **WHO ATC & PubChem** | Phase 1 | ATC classification tree, chemical formulas, molecular weights, CAS/InChIKey. | Open/public reference data; attribute WHO Collaborating Centre for ATC codes. |
| **Pharmacist YAML Rules** | Phase 2 | ONC High-Priority DDIs, FDA CYP450/QT/serotonergic rules, renal/weight dosing, R1 side-chain allergy rules. | Self-authored, evidence-cited from public FDA labels & PubMed studies. |
| **CPIC Guidelines** | Phase 3 | Level A gene-drug pharmacogenomics mappings (`CYP2C19`, `CYP2D6`, `SLCO1B1`, `CYP2C9/VKORC1`, `TPMT/NUDT15`). | Open CC0/public clinical guideline data (GitHub/CPIC). |
| **Health Canada DPD** | Phase 3 | Canadian `DIN` marketed products, brands, manufacturers, active ingredients. | Open Government Licence – Canada (clean CSV/REST exports, no TRUD wall). |

---

## 9. Security, Go Engineering & Clinical Safety Checklist

Lessons extracted from the initial architecture/code review—treat these as non-negotiable engineering invariants:

1. **No SQL Injection**: Use `sqlc` parameterized queries everywhere; enforce strict allowlist maps (`map[string]string`) for any dynamic `ORDER BY` field.
2. **Correct Middleware Ordering**: `Trace/RequestID` → `Recovery` → `PHI-Safe Access Log` → **`Auth`** → **`RateLimit`** (so rate limiter actually sees authenticated tier & key ID).
3. **Hardened Auth**: Store API keys as `key_prefix` + `SHA-256(secret)` with `subtle.ConstantTimeCompare`. If JWTs are added later, strictly assert `token.Method` (`*jwt.SigningMethodHMAC` / RSA).
4. **Atomic Rate Limiting**: Use a single Redis Lua script (token bucket or sliding window) so increment + TTL expiry are atomic.
5. **Cache Safety**: Key Redis cache by `dataset_version` + entity ID + sorted `include` params (preventing cache poisoning across different `include` flags or stale snapshots), and serialize explicitly as JSON (`[]byte`), never raw Go pointers.
6. **Zero Silent Clinical Failures**:
   * Empty interaction results MUST return `highest_severity: "none"` (never `"minor"`).
   * Unrecognized medication/allergy codes MUST set `incomplete_evaluation: true` and list `unmapped_inputs`.
   * Enforce strict request payload bounds (e.g., max 50 drugs per CDS call, max 100 codes per resolve call).
   * Never map internal DB errors to `404 Not Found`—translate only `pgx.ErrNoRows` to domain `ErrNotFound`.
7. **Exact Clinical Math**: Use `shopspring/decimal` for all doses, strengths, weights, CrCl, eGFR, and BSA (never `float64`).
8. **PHI-Safe Logging**: Never log CDS request/response bodies—log only route, status, latency, `request_id`, `dataset_version`, and alert counts.
9. **Natural-Key ETL Upserts**: Deduplicate ETL loads on canonical natural keys (`unii`, `rxcui`, `package_code`), using `pgx.CopyFrom` into staging/version-scoped tables—never row-by-row `INSERT` loops on random UUIDs.

---

## 10. 4-Phase Implementation Roadmap & Verification Plan

### Phase 1 — Foundation, Schema, Core Drug Knowledge API & Seed ETL (Weeks 1–3)
* Set up Go module, `deployments/docker-compose.yml` (PostgreSQL 16 + Redis 7), multi-stage distroless `Dockerfile`, `.golangci.yml`, and `docs/adr/001–007`.
* Apply `migrations/00001_initial_schema.sql`, configure `sqlc` (`pgx/v5` + `shopspring/decimal`), and write core SQL queries (`datasets`, `substances`, `drugs`, `codes`, `apikeys`).
* Author `api/openapi.yaml` (OpenAPI 3.1) and wire `chi` + `oapi-codegen` + RFC 9457 errors + SHA-256 API key auth + atomic Redis Lua rate limiter + `ETag`/`X-Dataset-Version` caching.
* Build `cmd/etl` with a fast `--seed` mode (~100 high-impact real drugs) and full OpenFDA/RxNorm/WHO ATC/PubChem extractors + atomic snapshot publishing.

### Phase 2 — Flagship Pure-Go CDS Engine (Weeks 4–6)
* Implement pure Go domain engines (`metrics`, `ddi`, `dosing`, `allergy`, `regimen`) with zero I/O and exact `decimal` arithmetic.
* Author JSON-Schema-validated YAML clinical rule packs (50+ high-priority DDIs, 20+ renal/narrow-TI dosing rules, beta-lactam R1 side-chain & sulfonamide allergy rules).
* Expose `/v1/cds/regimen-review`, `/v1/cds/interactions/check`, `/v1/cds/dosing/evaluate`, and `/v1/cds/allergies/check`.
* Wire automated **ETL Clinical Verification Gate** (`cmd/etl verify`) that blocks snapshot promotion if golden clinical safety assertions fail.

### Phase 3 — Healthcare Interoperability, PGx & Multi-Region Proof (Weeks 7–8)
* Add `internal/domain/cds/pgx` + CPIC Level A YAML rules (`CYP2C19`, `CYP2D6`, `SLCO1B1`, `CYP2C9/VKORC1`, `TPMT/NUDT15`).
* Add read-only HL7 **FHIR R4 `MedicationKnowledge`** endpoint (`/fhir/r4/MedicationKnowledge/{id}`).
* Add **Health Canada DPD** ETL extractor mapping Canadian `DIN` products onto canonical `substances`.

### Phase 4 — Observability, Benchmarks & Portfolio Polish (Weeks 9–10)
* Add OpenTelemetry tracing (HTTP + `pgx` + Redis) and Prometheus metrics (`http_request_duration_seconds`, `cds_alerts_total`, `etl_snapshot_duration_seconds`) + Grafana dashboard in `docker-compose.yml`.
* Run `k6` load tests (target: **p95 < 50ms** search/lookup, **p95 < 100ms** full regimen review, **0% 5xx**) and publish reproducible numbers in `README.md`.
* Add GitHub Actions CI (`golangci-lint`, `govulncheck`, `sqlc vet`, OpenAPI lint, unit/clinical tests, `testcontainers-go` integration suite) and interactive Scalar/Swagger docs.

### Verification Commands (Target Suite)
```bash
# 1. Pure domain & pharmacist-authored golden clinical tests
go test -race -v ./internal/domain/... ./tests/clinical/...

# 2. Codegen, lint & security checks
sqlc vet && golangci-lint run && govulncheck ./...

# 3. Integration tests (ephemeral Postgres 16 + Redis 7 via testcontainers-go)
go test -tags=integration -race -v ./tests/integration/...

# 4. End-to-end ETL seed + clinical verification gate + atomic publish
go run ./cmd/etl run --seed --verify --publish

# 5. Load benchmark
k6 run tests/load/regimen_review.js
```

### Golden Clinical Verification Matrix (Must Always Pass)
1. Obese female Cockcroft-Gault selects **AdjBW** (when ABW > 120% IBW) and matches hand-calculated CrCl within ±0.1 mL/min.
2. **Metformin** flags `contraindicated` at eGFR < 30 mL/min/1.73m² and `adjust_and_caution` (max 1000 mg/day) at eGFR 30–44.
3. **Clarithromycin + Simvastatin** returns `contraindicated` with `precipitant=clarithromycin`, `object=simvastatin`.
4. **Lisinopril + Hydrochlorothiazide + Oral Ibuprofen** triggers `DDI-MULTI-TRIPLE-WHAMMY`; **topical diclofenac** does *not*.
5. **Amoxicillin** IgE anaphylaxis allergy flags `high` cross-reactivity with **Cephalexin** (shared R1 side chain) and `low`/`negligible` with **Cefazolin** (distinct R1 side chain).
6. Clean 2-drug regimen returns `highest_severity: "none"` (never `"minor"`).
7. Unrecognized NDC sets `incomplete_evaluation: true` and populates `unmapped_inputs`.

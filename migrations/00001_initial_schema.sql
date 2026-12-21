-- +goose Up
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gin;

-- 1. Dataset Versioning & Provenance (Atomic Snapshot Control)
CREATE TABLE dataset_versions (
    version_id      TEXT PRIMARY KEY,
    status          TEXT NOT NULL CHECK (status IN ('staging', 'verified', 'active', 'archived')),
    is_active       BOOLEAN NOT NULL DEFAULT FALSE,
    manifest        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at    TIMESTAMPTZ
);

-- Declarative guarantee: at most ONE active dataset version at any instant (zero PL/pgSQL)
CREATE UNIQUE INDEX idx_dataset_versions_single_active
    ON dataset_versions (is_active)
    WHERE is_active = TRUE;

CREATE TABLE provenance_sources (
    source_id       TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    authority       TEXT NOT NULL,
    license_type    TEXT NOT NULL,
    homepage_url    TEXT NOT NULL
);

-- 2. Substances (Active Ingredients / Chemical & Biological Moieties)
CREATE TABLE substances (
    substance_id        UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    unii                TEXT,
    cas_number          TEXT,
    inchikey            TEXT,
    inn_name            TEXT NOT NULL,
    display_name        TEXT NOT NULL,
    substance_type      TEXT NOT NULL CHECK (substance_type IN ('moiety', 'salt', 'ester', 'biologic', 'combination_component')),
    parent_moiety_id    UUID REFERENCES substances(substance_id),
    molecular_formula   TEXT,
    molecular_weight    NUMERIC(12, 4),
    pk_profile          JSONB NOT NULL DEFAULT '{}'::jsonb,
    clinical_flags      JSONB NOT NULL DEFAULT '{}'::jsonb,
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
    code                TEXT NOT NULL,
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
    rxcui               TEXT,
    canonical_name      TEXT NOT NULL,
    dosage_form         TEXT NOT NULL,
    route               TEXT NOT NULL,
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
CREATE INDEX idx_clinical_drugs_ver   ON clinical_drugs (dataset_version_id);

CREATE TABLE clinical_drug_ingredients (
    clinical_drug_id                UUID NOT NULL REFERENCES clinical_drugs(clinical_drug_id) ON DELETE CASCADE,
    substance_id                    UUID NOT NULL REFERENCES substances(substance_id),
    basis_of_strength_substance_id  UUID REFERENCES substances(substance_id),
    numerator_value                 NUMERIC(14, 6) NOT NULL CHECK (numerator_value > 0),
    numerator_ucum                  TEXT NOT NULL,
    denominator_value               NUMERIC(14, 6) NOT NULL DEFAULT 1 CHECK (denominator_value > 0),
    denominator_ucum                TEXT NOT NULL DEFAULT '1',
    PRIMARY KEY (clinical_drug_id, substance_id)
);

CREATE INDEX idx_cdi_substance ON clinical_drug_ingredients (substance_id);

-- 5. Marketed Products & Packages (Multi-Region Ready: US NDC, Canada DIN, etc.)
CREATE TABLE products (
    product_id          UUID PRIMARY KEY,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    clinical_drug_id    UUID NOT NULL REFERENCES clinical_drugs(clinical_drug_id) ON DELETE CASCADE,
    country_code        CHAR(2) NOT NULL,
    brand_name          TEXT NOT NULL,
    is_generic          BOOLEAN NOT NULL DEFAULT FALSE,
    manufacturer_name   TEXT,
    regulatory_agency   TEXT NOT NULL,
    marketing_status    TEXT NOT NULL CHECK (marketing_status IN ('active', 'discontinued', 'withdrawn', 'tentative')),
    approval_number     TEXT,
    approval_date       DATE,
    imprint_data        JSONB NOT NULL DEFAULT '{}'::jsonb,
    monograph_sections  JSONB NOT NULL DEFAULT '{}'::jsonb,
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
    package_code        TEXT NOT NULL,
    raw_code            TEXT NOT NULL,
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
    mechanism_category  TEXT NOT NULL,
    directionality      TEXT NOT NULL CHECK (directionality IN ('directed', 'symmetric', 'group')),
    match_spec          JSONB NOT NULL,
    clinical_effects    TEXT NOT NULL,
    management          TEXT NOT NULL,
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE dosing_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    substance_id        UUID NOT NULL REFERENCES substances(substance_id) ON DELETE CASCADE,
    population          TEXT NOT NULL CHECK (population IN ('adult', 'pediatric', 'geriatric', 'neonatal')),
    indication_code     TEXT,
    indication_label    TEXT NOT NULL,
    route               TEXT NOT NULL,
    rule_spec           JSONB NOT NULL,
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE allergy_cross_reactivity_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    allergen_group_code TEXT NOT NULL,
    target_group_code   TEXT NOT NULL,
    mechanism           TEXT NOT NULL,
    risk_level          TEXT NOT NULL CHECK (risk_level IN ('high', 'moderate', 'low', 'negligible')),
    guidance            TEXT NOT NULL,
    citations           JSONB NOT NULL,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE TABLE pgx_rules (
    rule_id             TEXT NOT NULL,
    dataset_version_id  TEXT NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    gene                TEXT NOT NULL,
    phenotype           TEXT NOT NULL,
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
    key_prefix          TEXT NOT NULL UNIQUE,
    key_hash            BYTEA NOT NULL,
    owner_name          TEXT NOT NULL,
    tier                TEXT NOT NULL CHECK (tier IN ('free', 'developer', 'enterprise')),
    is_active           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at          TIMESTAMPTZ
);

-- +goose Down
DROP TABLE IF EXISTS api_keys;
DROP TABLE IF EXISTS pgx_rules;
DROP TABLE IF EXISTS allergy_cross_reactivity_rules;
DROP TABLE IF EXISTS dosing_rules;
DROP TABLE IF EXISTS interaction_rules;
DROP TABLE IF EXISTS external_codes;
DROP TABLE IF EXISTS product_packages;
DROP TABLE IF EXISTS products;
DROP TABLE IF EXISTS clinical_drug_ingredients;
DROP TABLE IF EXISTS clinical_drugs;
DROP TABLE IF EXISTS substance_classes;
DROP TABLE IF EXISTS pharm_classes;
DROP TABLE IF EXISTS substances;
DROP TABLE IF EXISTS provenance_sources;
DROP TABLE IF EXISTS dataset_versions;

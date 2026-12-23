-- +goose Up
-- 1. Explicit CDS clinical rule coverage classification on substances
ALTER TABLE substances
    ADD COLUMN cds_coverage TEXT NOT NULL DEFAULT 'catalog_only'
    CHECK (cds_coverage IN ('full', 'partial', 'catalog_only'));

CREATE INDEX idx_substances_coverage ON substances (dataset_version_id, cds_coverage);

-- 2. Denormalized search document on clinical_drugs (canonical name + brand names + INNs + ATC codes)
-- Allows single-table GIN index bitmap scans at 50k+ drugs and 150k+ products.
ALTER TABLE clinical_drugs
    ADD COLUMN search_document TEXT NOT NULL DEFAULT '',
    ADD COLUMN search_vector_all TSVECTOR GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(canonical_name, '')), 'A') ||
        setweight(to_tsvector('english', coalesce(search_document, '')), 'B')
    ) STORED;

CREATE INDEX idx_clinical_drugs_fts_all  ON clinical_drugs USING GIN (search_vector_all);
CREATE INDEX idx_clinical_drugs_doc_trgm ON clinical_drugs USING GIN (search_document gin_trgm_ops);
CREATE INDEX idx_clinical_drugs_rxcui    ON clinical_drugs (dataset_version_id, rxcui) WHERE rxcui IS NOT NULL;

-- 3. Covering indexes for paginated products & batched package lookups
CREATE INDEX idx_products_ver_drug_sort ON products (dataset_version_id, clinical_drug_id, is_generic, brand_name);
CREATE INDEX idx_product_packages_prod  ON product_packages (product_id);

-- 4. Allow snapshot pruning (DELETE FROM dataset_versions) to cascade cleanly across all child FKs
ALTER TABLE substances
    DROP CONSTRAINT IF EXISTS substances_parent_moiety_id_fkey,
    ADD CONSTRAINT substances_parent_moiety_id_fkey
        FOREIGN KEY (parent_moiety_id) REFERENCES substances(substance_id) ON DELETE CASCADE;

ALTER TABLE pharm_classes
    DROP CONSTRAINT IF EXISTS pharm_classes_parent_class_id_fkey,
    ADD CONSTRAINT pharm_classes_parent_class_id_fkey
        FOREIGN KEY (parent_class_id) REFERENCES pharm_classes(class_id) ON DELETE CASCADE;

ALTER TABLE clinical_drug_ingredients
    DROP CONSTRAINT IF EXISTS clinical_drug_ingredients_substance_id_fkey,
    ADD CONSTRAINT clinical_drug_ingredients_substance_id_fkey
        FOREIGN KEY (substance_id) REFERENCES substances(substance_id) ON DELETE CASCADE,
    DROP CONSTRAINT IF EXISTS clinical_drug_ingredients_basis_of_strength_substance_id_fkey,
    ADD CONSTRAINT clinical_drug_ingredients_basis_of_strength_substance_id_fkey
        FOREIGN KEY (basis_of_strength_substance_id) REFERENCES substances(substance_id) ON DELETE SET NULL;

-- Backfill existing clinical_drugs rows so search_document is populated immediately after migration
UPDATE clinical_drugs cd
SET search_document = trim(concat_ws(' ',
    cd.canonical_name,
    cd.dosage_form,
    cd.route,
    (SELECT string_agg(DISTINCT s.inn_name || ' ' || s.display_name, ' ')
     FROM clinical_drug_ingredients cdi
     JOIN substances s ON s.substance_id = cdi.substance_id
     WHERE cdi.clinical_drug_id = cd.clinical_drug_id),
    (SELECT string_agg(DISTINCT p.brand_name, ' ')
     FROM products p
     WHERE p.clinical_drug_id = cd.clinical_drug_id),
    (SELECT string_agg(DISTINCT pc.code, ' ')
     FROM clinical_drug_ingredients cdi
     JOIN substances s ON s.substance_id = cdi.substance_id
     JOIN substance_classes sc ON sc.substance_id = COALESCE(s.parent_moiety_id, s.substance_id)
     JOIN pharm_classes pc ON pc.class_id = sc.class_id AND pc.system = 'WHO_ATC'
     WHERE cdi.clinical_drug_id = cd.clinical_drug_id)
));

-- +goose Down
ALTER TABLE clinical_drug_ingredients
    DROP CONSTRAINT IF EXISTS clinical_drug_ingredients_basis_of_strength_substance_id_fkey,
    ADD CONSTRAINT clinical_drug_ingredients_basis_of_strength_substance_id_fkey
        FOREIGN KEY (basis_of_strength_substance_id) REFERENCES substances(substance_id),
    DROP CONSTRAINT IF EXISTS clinical_drug_ingredients_substance_id_fkey,
    ADD CONSTRAINT clinical_drug_ingredients_substance_id_fkey
        FOREIGN KEY (substance_id) REFERENCES substances(substance_id);

ALTER TABLE pharm_classes
    DROP CONSTRAINT IF EXISTS pharm_classes_parent_class_id_fkey,
    ADD CONSTRAINT pharm_classes_parent_class_id_fkey
        FOREIGN KEY (parent_class_id) REFERENCES pharm_classes(class_id);

ALTER TABLE substances
    DROP CONSTRAINT IF EXISTS substances_parent_moiety_id_fkey,
    ADD CONSTRAINT substances_parent_moiety_id_fkey
        FOREIGN KEY (parent_moiety_id) REFERENCES substances(substance_id);

DROP INDEX IF EXISTS idx_product_packages_prod;
DROP INDEX IF EXISTS idx_products_ver_drug_sort;
DROP INDEX IF EXISTS idx_clinical_drugs_rxcui;
DROP INDEX IF EXISTS idx_clinical_drugs_doc_trgm;
DROP INDEX IF EXISTS idx_clinical_drugs_fts_all;
ALTER TABLE clinical_drugs
    DROP COLUMN IF EXISTS search_vector_all,
    DROP COLUMN IF EXISTS search_document;
DROP INDEX IF EXISTS idx_substances_coverage;
ALTER TABLE substances
    DROP COLUMN IF EXISTS cds_coverage;

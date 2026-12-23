-- name: InsertClinicalDrug :exec
INSERT INTO clinical_drugs (
    clinical_drug_id, dataset_version_id, rxcui, canonical_name,
    dosage_form, route, is_combination, provenance
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8
);

-- name: InsertClinicalDrugIngredient :exec
INSERT INTO clinical_drug_ingredients (
    clinical_drug_id, substance_id, basis_of_strength_substance_id,
    numerator_value, numerator_ucum, denominator_value, denominator_ucum
) VALUES (
    $1, $2, $3,
    $4, $5, $6, $7
);

-- name: InsertProduct :exec
INSERT INTO products (
    product_id, dataset_version_id, clinical_drug_id, country_code,
    brand_name, is_generic, manufacturer_name, regulatory_agency,
    marketing_status, approval_number, approval_date,
    imprint_data, monograph_sections, provenance
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8,
    $9, $10, $11,
    $12, $13, $14
);

-- name: InsertProductPackage :exec
INSERT INTO product_packages (
    package_id, product_id, code_system, package_code, raw_code, package_description
) VALUES (
    $1, $2, $3, $4, $5, $6
);

-- name: GetClinicalDrugByID :one
SELECT
    clinical_drug_id, dataset_version_id, rxcui, canonical_name,
    dosage_form, route, is_combination, provenance, created_at
FROM clinical_drugs
WHERE clinical_drug_id = $1 AND dataset_version_id = $2;

-- name: GetClinicalDrugByRxCUI :one
SELECT
    clinical_drug_id, dataset_version_id, rxcui, canonical_name,
    dosage_form, route, is_combination, provenance, created_at
FROM clinical_drugs
WHERE rxcui = $1 AND dataset_version_id = $2;

-- name: GetClinicalDrugIngredients :many
SELECT
    cdi.clinical_drug_id,
    cdi.substance_id,
    s.unii AS substance_unii,
    s.inn_name AS substance_inn_name,
    s.display_name AS substance_display_name,
    s.substance_type,
    s.parent_moiety_id,
    s.cds_coverage,
    COALESCE(pm.cds_coverage, s.cds_coverage)::text AS effective_cds_coverage,
    cdi.basis_of_strength_substance_id,
    bos.inn_name AS basis_of_strength_name,
    cdi.numerator_value,
    cdi.numerator_ucum,
    cdi.denominator_value,
    cdi.denominator_ucum
FROM clinical_drug_ingredients cdi
JOIN substances s ON s.substance_id = cdi.substance_id
LEFT JOIN substances pm ON pm.substance_id = s.parent_moiety_id
LEFT JOIN substances bos ON bos.substance_id = cdi.basis_of_strength_substance_id
WHERE cdi.clinical_drug_id = $1
ORDER BY s.inn_name;

-- name: GetProductsByClinicalDrug :many
SELECT
    product_id, clinical_drug_id, country_code, brand_name, is_generic,
    manufacturer_name, regulatory_agency, marketing_status, approval_number,
    approval_date, imprint_data, monograph_sections, provenance
FROM products
WHERE clinical_drug_id = $1
  AND dataset_version_id = $2
  AND (sqlc.narg('country_code')::char(2) IS NULL OR country_code = sqlc.narg('country_code'))
ORDER BY is_generic ASC, brand_name ASC;

-- name: GetProductsByClinicalDrugPaginated :many
SELECT
    product_id, clinical_drug_id, country_code, brand_name, is_generic,
    manufacturer_name, regulatory_agency, marketing_status, approval_number,
    approval_date, imprint_data, monograph_sections, provenance
FROM products
WHERE clinical_drug_id = $1
  AND dataset_version_id = $2
  AND (sqlc.narg('country_code')::char(2) IS NULL OR country_code = sqlc.narg('country_code'))
ORDER BY is_generic ASC, brand_name ASC, product_id ASC
LIMIT sqlc.arg('page_limit')
OFFSET sqlc.arg('page_offset');

-- name: CountProductsByClinicalDrug :one
SELECT COUNT(*)::bigint AS total_count
FROM products
WHERE clinical_drug_id = $1
  AND dataset_version_id = $2
  AND (sqlc.narg('country_code')::char(2) IS NULL OR country_code = sqlc.narg('country_code'));

-- name: GetPackagesByProductID :many
SELECT package_id, product_id, code_system, package_code, raw_code, package_description
FROM product_packages
WHERE product_id = $1
ORDER BY code_system, package_code;

-- name: GetPackagesByProductIDs :many
SELECT package_id, product_id, code_system, package_code, raw_code, package_description
FROM product_packages
WHERE product_id = ANY(sqlc.arg('product_ids')::uuid[])
ORDER BY product_id, code_system, package_code;

-- name: RefreshClinicalDrugSearchDocuments :exec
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
))
WHERE cd.dataset_version_id = $1;

-- name: SearchClinicalDrugs :many
SELECT
    cd.clinical_drug_id,
    cd.rxcui,
    cd.canonical_name,
    cd.dosage_form,
    cd.route,
    cd.is_combination,
    GREATEST(
        CASE WHEN sqlc.arg('query')::text = '' THEN 1.0::real
             ELSE word_similarity(sqlc.arg('query')::text, cd.search_document)
        END,
        CASE WHEN sqlc.arg('query')::text = '' THEN 0.0::real
             ELSE ts_rank(cd.search_vector_all, plainto_tsquery('english', sqlc.arg('query')::text))
        END
    )::real AS relevance_score
FROM clinical_drugs cd
WHERE cd.dataset_version_id = sqlc.arg('dataset_version_id')
  AND (
      sqlc.arg('query')::text = ''
      OR cd.search_vector_all @@ plainto_tsquery('english', sqlc.arg('query')::text)
      OR cd.search_document ILIKE '%' || sqlc.arg('query')::text || '%'
      OR sqlc.arg('query')::text <% cd.search_document
  )
  AND (sqlc.narg('route')::text IS NULL OR cd.route = UPPER(sqlc.narg('route')::text))
  AND (sqlc.narg('country_code')::char(2) IS NULL OR EXISTS (
      SELECT 1 FROM products p
      WHERE p.clinical_drug_id = cd.clinical_drug_id
        AND p.dataset_version_id = cd.dataset_version_id
        AND p.country_code = UPPER(sqlc.narg('country_code')::char(2))
  ))
  AND (sqlc.narg('atc_prefix')::text IS NULL OR EXISTS (
      SELECT 1 FROM clinical_drug_ingredients cdi
      JOIN substances s ON s.substance_id = cdi.substance_id
      JOIN substance_classes sc ON sc.substance_id = COALESCE(s.parent_moiety_id, s.substance_id)
      JOIN pharm_classes pc ON pc.class_id = sc.class_id
      WHERE cdi.clinical_drug_id = cd.clinical_drug_id
        AND pc.system = 'WHO_ATC'
        AND pc.code LIKE UPPER(sqlc.narg('atc_prefix')::text) || '%'
  ))
ORDER BY relevance_score DESC, cd.canonical_name ASC
LIMIT sqlc.arg('page_limit')
OFFSET sqlc.arg('page_offset');

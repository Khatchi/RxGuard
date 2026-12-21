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

-- name: GetClinicalDrugIngredients :many
SELECT
    cdi.clinical_drug_id,
    cdi.substance_id,
    s.unii AS substance_unii,
    s.inn_name AS substance_inn_name,
    s.display_name AS substance_display_name,
    s.substance_type,
    s.parent_moiety_id,
    cdi.basis_of_strength_substance_id,
    bos.inn_name AS basis_of_strength_name,
    cdi.numerator_value,
    cdi.numerator_ucum,
    cdi.denominator_value,
    cdi.denominator_ucum
FROM clinical_drug_ingredients cdi
JOIN substances s ON s.substance_id = cdi.substance_id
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

-- name: GetPackagesByProductID :many
SELECT package_id, product_id, code_system, package_code, raw_code, package_description
FROM product_packages
WHERE product_id = $1
ORDER BY code_system, package_code;

-- name: SearchClinicalDrugs :many
SELECT DISTINCT
    cd.clinical_drug_id,
    cd.rxcui,
    cd.canonical_name,
    cd.dosage_form,
    cd.route,
    cd.is_combination,
    GREATEST(
        CASE WHEN sqlc.arg('query')::text = '' THEN 1.0::real
             ELSE similarity(cd.canonical_name, sqlc.arg('query')::text)
        END,
        CASE WHEN sqlc.arg('query')::text = '' THEN 0.0::real
             ELSE ts_rank(cd.search_vector, plainto_tsquery('english', sqlc.arg('query')::text))
        END
    )::real AS relevance_score
FROM clinical_drugs cd
LEFT JOIN clinical_drug_ingredients cdi ON cdi.clinical_drug_id = cd.clinical_drug_id
LEFT JOIN substances s ON s.substance_id = cdi.substance_id
LEFT JOIN substance_classes sc ON sc.substance_id = COALESCE(s.parent_moiety_id, s.substance_id)
LEFT JOIN pharm_classes pc ON pc.class_id = sc.class_id AND pc.system = 'WHO_ATC'
LEFT JOIN products p ON p.clinical_drug_id = cd.clinical_drug_id
WHERE cd.dataset_version_id = sqlc.arg('dataset_version_id')
  AND (
      sqlc.arg('query')::text = ''
      OR cd.search_vector @@ plainto_tsquery('english', sqlc.arg('query')::text)
      OR cd.canonical_name ILIKE '%' || sqlc.arg('query')::text || '%'
      OR similarity(cd.canonical_name, sqlc.arg('query')::text) > 0.25
      OR p.brand_name ILIKE '%' || sqlc.arg('query')::text || '%'
      OR similarity(p.brand_name, sqlc.arg('query')::text) > 0.30
      OR s.inn_name ILIKE '%' || sqlc.arg('query')::text || '%'
  )
  AND (sqlc.narg('route')::text IS NULL OR cd.route = UPPER(sqlc.narg('route')::text))
  AND (sqlc.narg('country_code')::char(2) IS NULL OR p.country_code = UPPER(sqlc.narg('country_code')::char(2)))
  AND (sqlc.narg('atc_prefix')::text IS NULL OR pc.code LIKE UPPER(sqlc.narg('atc_prefix')::text) || '%')
ORDER BY relevance_score DESC, cd.canonical_name ASC
LIMIT sqlc.arg('page_limit')
OFFSET sqlc.arg('page_offset');

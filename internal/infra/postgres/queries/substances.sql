-- name: InsertSubstance :exec
INSERT INTO substances (
    substance_id, dataset_version_id, unii, cas_number, inchikey,
    inn_name, display_name, substance_type, parent_moiety_id,
    molecular_formula, molecular_weight, pk_profile, clinical_flags, provenance
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9,
    $10, $11, $12, $13, $14
);

-- name: GetSubstanceByID :one
SELECT
    substance_id, dataset_version_id, unii, cas_number, inchikey,
    inn_name, display_name, substance_type, parent_moiety_id,
    molecular_formula, molecular_weight, pk_profile, clinical_flags,
    cds_coverage, provenance, created_at
FROM substances
WHERE substance_id = $1 AND dataset_version_id = $2;

-- name: SetSubstancesCoverage :exec
UPDATE substances
SET cds_coverage = sqlc.arg('cds_coverage')
WHERE dataset_version_id = sqlc.arg('dataset_version_id')
  AND substance_id = ANY(sqlc.arg('substance_ids')::uuid[]);

-- name: GetChildSaltsByMoietyID :many
SELECT
    substance_id, unii, inn_name, display_name, substance_type
FROM substances
WHERE parent_moiety_id = $1 AND dataset_version_id = $2
ORDER BY display_name;

-- name: InsertPharmClass :exec
INSERT INTO pharm_classes (class_id, dataset_version_id, system, code, name, parent_class_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (dataset_version_id, system, code) DO NOTHING;

-- name: LinkSubstanceClass :exec
INSERT INTO substance_classes (substance_id, class_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: GetClassesBySubstanceID :many
SELECT pc.class_id, pc.system, pc.code, pc.name, pc.parent_class_id
FROM pharm_classes pc
JOIN substance_classes sc ON sc.class_id = pc.class_id
WHERE sc.substance_id = $1
ORDER BY pc.system, pc.code;

-- name: GetClassesBySubstanceIDs :many
SELECT sc.substance_id, pc.class_id, pc.system, pc.code, pc.name
FROM pharm_classes pc
JOIN substance_classes sc ON sc.class_id = pc.class_id
WHERE sc.substance_id = ANY(sqlc.arg('substance_ids')::uuid[])
ORDER BY sc.substance_id, pc.system, pc.code;

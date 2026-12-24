-- name: GetActiveDatasetVersion :one
SELECT version_id, status, is_active, manifest, created_at, published_at
FROM dataset_versions
WHERE is_active = TRUE
LIMIT 1;

-- name: CreateDatasetVersion :one
INSERT INTO dataset_versions (version_id, status, is_active, manifest)
VALUES ($1, $2, FALSE, $3)
RETURNING version_id, status, is_active, manifest, created_at, published_at;

-- name: UpdateDatasetVersionManifest :exec
UPDATE dataset_versions
SET manifest = $2
WHERE version_id = $1;

-- name: ArchiveActiveDatasetVersions :exec
UPDATE dataset_versions
SET is_active = FALSE,
    status = 'archived'
WHERE is_active = TRUE;

-- name: ActivateDatasetVersion :one
UPDATE dataset_versions
SET is_active = TRUE,
    status = 'active',
    published_at = NOW()
WHERE version_id = $1
RETURNING version_id, status, is_active, manifest, created_at, published_at;

-- name: UpsertProvenanceSource :exec
INSERT INTO provenance_sources (source_id, name, authority, license_type, homepage_url)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (source_id) DO UPDATE SET
    name = EXCLUDED.name,
    authority = EXCLUDED.authority,
    license_type = EXCLUDED.license_type,
    homepage_url = EXCLUDED.homepage_url;

-- name: ListProvenanceSources :many
SELECT source_id, name, authority, license_type, homepage_url
FROM provenance_sources
ORDER BY source_id;

-- name: ListDatasetVersions :many
SELECT version_id, status, is_active, manifest, created_at, published_at
FROM dataset_versions
ORDER BY created_at DESC, version_id DESC;

-- name: DeleteDatasetVersion :exec
DELETE FROM dataset_versions
WHERE version_id = $1 AND is_active = FALSE;

-- name: GetActiveDatasetMetrics :one
SELECT
    dv.version_id,
    dv.published_at,
    (SELECT COUNT(*)::bigint FROM clinical_drugs cd WHERE cd.dataset_version_id = dv.version_id) AS drugs_total,
    (SELECT COUNT(*)::bigint FROM products p WHERE p.dataset_version_id = dv.version_id) AS products_total,
    (SELECT COUNT(*)::bigint FROM substances s WHERE s.dataset_version_id = dv.version_id AND s.cds_coverage IN ('full', 'partial')) AS screened_substances_total,
    (SELECT COUNT(*)::bigint FROM substances s WHERE s.dataset_version_id = dv.version_id AND s.cds_coverage = 'catalog_only') AS catalog_only_substances_total
FROM dataset_versions dv
WHERE dv.is_active = TRUE
LIMIT 1;

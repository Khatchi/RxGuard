-- name: InsertExternalCode :exec
INSERT INTO external_codes (
    dataset_version_id, code_system, code_value, entity_type, entity_id, is_primary
) VALUES (
    $1, $2, $3, $4, $5, $6
) ON CONFLICT DO NOTHING;

-- name: ResolveExternalCode :many
SELECT
    code_system,
    code_value,
    entity_type,
    entity_id,
    is_primary
FROM external_codes
WHERE dataset_version_id = $1
  AND code_system = $2
  AND code_value = $3
ORDER BY is_primary DESC, entity_type ASC;

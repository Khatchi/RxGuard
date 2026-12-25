-- name: GetActiveAPIKeyByPrefix :one
SELECT key_id, key_prefix, key_hash, owner_name, tier, is_active, created_at, revoked_at
FROM api_keys
WHERE key_prefix = $1 AND is_active = TRUE AND revoked_at IS NULL;

-- name: InsertAPIKey :exec
INSERT INTO api_keys (key_id, key_prefix, key_hash, owner_name, tier)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (key_prefix) DO NOTHING;

-- name: ListAPIKeys :many
SELECT key_id, key_prefix, owner_name, tier, is_active, created_at, revoked_at
FROM api_keys
ORDER BY created_at DESC;

-- name: RevokeAPIKeyByPrefix :one
UPDATE api_keys
SET is_active = FALSE, revoked_at = NOW()
WHERE key_prefix = $1 AND is_active = TRUE
RETURNING key_id, key_prefix, owner_name, tier, is_active, created_at, revoked_at;

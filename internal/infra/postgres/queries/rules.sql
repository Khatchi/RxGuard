-- name: InsertInteractionRule :exec
INSERT INTO interaction_rules (
    rule_id, dataset_version_id, rule_kind, severity, evidence_level,
    mechanism_category, directionality, match_spec, clinical_effects,
    management, citations
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9,
    $10, $11
);

-- name: ListInteractionRulesByVersion :many
SELECT
    rule_id, dataset_version_id, rule_kind, severity, evidence_level,
    mechanism_category, directionality, match_spec, clinical_effects,
    management, citations
FROM interaction_rules
WHERE dataset_version_id = $1
ORDER BY rule_id;

-- name: InsertDosingRule :exec
INSERT INTO dosing_rules (
    rule_id, dataset_version_id, substance_id, population,
    indication_code, indication_label, route, rule_spec, citations
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8, $9
);

-- name: ListDosingRulesByVersion :many
SELECT
    rule_id, dataset_version_id, substance_id, population,
    indication_code, indication_label, route, rule_spec, citations
FROM dosing_rules
WHERE dataset_version_id = $1
ORDER BY rule_id;

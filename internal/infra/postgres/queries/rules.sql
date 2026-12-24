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

-- name: ListDosingRulesWithSubstanceByVersion :many
SELECT
    dr.rule_id,
    dr.dataset_version_id,
    dr.substance_id,
    s.unii AS substance_unii,
    s.inn_name AS substance_inn_name,
    s.display_name AS substance_display_name,
    dr.population,
    dr.indication_code,
    dr.indication_label,
    dr.route,
    dr.rule_spec,
    dr.citations
FROM dosing_rules dr
JOIN substances s ON s.substance_id = dr.substance_id
WHERE dr.dataset_version_id = $1
ORDER BY dr.rule_id;

-- name: InsertAllergyRule :exec
INSERT INTO allergy_cross_reactivity_rules (
    rule_id, dataset_version_id, allergen_group_code, target_group_code,
    mechanism, risk_level, guidance, citations
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8
);

-- name: ListAllergyRulesByVersion :many
SELECT
    rule_id, dataset_version_id, allergen_group_code, target_group_code,
    mechanism, risk_level, guidance, citations
FROM allergy_cross_reactivity_rules
WHERE dataset_version_id = $1
ORDER BY rule_id;

-- name: InsertPGxRule :exec
INSERT INTO pgx_rules (
    rule_id, dataset_version_id, gene, phenotype, substance_id,
    cpic_level, recommendation, implications, citations
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9
);

-- name: ListPGxRulesWithSubstanceByVersion :many
SELECT
    pr.rule_id,
    pr.dataset_version_id,
    pr.gene,
    pr.phenotype,
    pr.substance_id,
    s.unii AS substance_unii,
    s.display_name AS substance_display_name,
    pr.cpic_level,
    pr.recommendation,
    pr.implications,
    pr.citations
FROM pgx_rules pr
JOIN substances s ON s.substance_id = pr.substance_id
WHERE pr.dataset_version_id = $1
ORDER BY pr.rule_id;

-- name: InsertDuplicationRule :exec
INSERT INTO duplication_rules (
    rule_id, dataset_version_id, class_label, severity, max_allowed,
    match_spec, clinical_rationale, management, citations
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9
);

-- name: ListDuplicationRulesByVersion :many
SELECT
    rule_id, dataset_version_id, class_label, severity, max_allowed,
    match_spec, clinical_rationale, management, citations
FROM duplication_rules
WHERE dataset_version_id = $1
ORDER BY rule_id;

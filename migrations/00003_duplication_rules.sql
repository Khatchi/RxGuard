-- +goose Up
-- Declarative therapeutic duplication rules scoped per immutable dataset version (zero PL/pgSQL).
CREATE TABLE duplication_rules (
    rule_id             TEXT        NOT NULL,
    dataset_version_id  TEXT        NOT NULL REFERENCES dataset_versions(version_id) ON DELETE CASCADE,
    class_label         TEXT        NOT NULL,
    severity            TEXT        NOT NULL CHECK (severity IN ('contraindicated', 'major', 'moderate', 'minor')),
    max_allowed         SMALLINT    NOT NULL DEFAULT 1 CHECK (max_allowed >= 1),
    match_spec          JSONB       NOT NULL,
    clinical_rationale  TEXT        NOT NULL,
    management          TEXT        NOT NULL,
    citations           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    PRIMARY KEY (dataset_version_id, rule_id)
);

CREATE INDEX idx_duplication_rules_ver ON duplication_rules (dataset_version_id);

-- +goose Down
DROP TABLE IF EXISTS duplication_rules;

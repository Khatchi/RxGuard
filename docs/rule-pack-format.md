# External & Commercial Rule-Pack Format (`RuleBundle` v1)

RxGuard supports loading custom, hospital-formulary, or licensed commercial clinical rule packs (e.g., FDB, Medi-Span, DrugBank converters) **at runtime with zero Go recompilation**.

## Loading Methods (`cmd/etl`)

All three ingestion commands (`seed`, `ingest-us`, `ingest-global`) support two composable runtime extension flags layered on top of `--rules-dir`:

1. **Layered YAML Directories (`--extra-rules-dir`)**
   ```bash
   go run ./cmd/etl ingest-us \
     --download-ndc \
     --rules-dir data/clinical_rules \
     --extra-rules-dir /etc/rxguard/commercial_rules,/etc/rxguard/hospital_formulary \
     --verify --publish
   ```
   Each directory follows the standard subdirectory layout (`ddi/`, `dosing/`, `allergy/`, `pgx/`, `duplication/`).

2. **Vendor-Neutral Compiled Bundles (`--rule-bundle`)**
   ```bash
   go run ./cmd/etl ingest-us \
     --download-ndc \
     --rule-bundle /etc/rxguard/fdb_export.json,/etc/rxguard/local_overrides.yaml \
     --verify --publish
   ```
   Any converter written in Python, Go, Rust, or SQL can emit a single `.json` or `.yaml` file matching the `RuleBundle` schema below.

## Override & Deduplication Precedence

Loaders execute through `CompositeRuleLoader` in deterministic order:
1. Base `--rules-dir` (open pharmacist-curated YAML packs)
2. `--extra-rules-dir` (left to right)
3. `--cpic-table` (open CPIC CSV/TSV/ZIP)
4. `--rule-bundle` (left to right)

Later entries with the same `rule_id` cleanly override earlier rules; unique `rule_id` entries extend the active snapshot. All staged rules must pass the **30-check ETL Clinical Verification Gate** before atomic snapshot promotion.

## `RuleBundle` JSON Schema Example

```json
{
  "schema_version": "1.0",
  "provider_name": "acme-commercial-cds",
  "ddi_rules": [
    {
      "rule_id": "DDI-CUSTOM-EXAMPLE",
      "rule_kind": "pair",
      "severity": "major",
      "evidence_level": "established",
      "mechanism_category": "PK_CYP3A4_INHIBITION",
      "directionality": "directed",
      "match_spec": {
        "precipitant": { "type": "substance_unii", "values": ["H1250JIK0A"], "routes": ["ORAL"] },
        "object": { "type": "substance_unii", "values": ["1J444QC288"], "routes": ["ORAL"] }
      },
      "clinical_effects": "Increased systemic exposure and hypotension risk.",
      "management": "Consider alternative macrolide or monitor blood pressure closely.",
      "citations": [{ "source": "JAMA", "title": "Clarithromycin + CCB AKI", "pmid": "24217371" }]
    }
  ],
  "dosing_rules": [
    {
      "rule_id": "DOSE-CUSTOM-ACETAMINOPHEN",
      "substance_unii": "362O9ITL9D",
      "substance_name": "acetaminophen",
      "population": "adult",
      "indication_label": "Analgesia",
      "route": "ORAL",
      "rule_spec": { "weight_basis": "FIXED", "max_single_dose_mg": "1000", "max_daily_dose_mg": "3000" },
      "citations": [{ "source": "Hospital Formulary", "title": "Institutional APAP Daily Cap" }]
    }
  ],
  "allergy_rules": [],
  "pgx_rules": [],
  "duplication_rules": [
    {
      "rule_id": "DUP-CLASS-CUSTOM-NSAID",
      "class_label": "Systemic NSAIDs (Formulary Override)",
      "severity": "major",
      "max_allowed": 1,
      "match_spec": {
        "atc_prefixes": ["M01A"],
        "inn_list": ["ibuprofen", "naproxen", "meloxicam"],
        "exclude_routes": ["TOPICAL", "OPHTHALMIC", "OTIC"]
      },
      "clinical_rationale": "Duplicate systemic NSAIDs elevate GI hemorrhage and AKI risk.",
      "management": "Discontinue redundant systemic NSAID.",
      "citations": [{ "source": "FDA DailyMed SPL", "title": "NSAID Class Labeling" }]
    }
  ]
}
```

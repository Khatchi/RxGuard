# ADR-008: Streaming Bulk ETL, Cross-Border Reconciliation & CDS Coverage Transparency

- **Status**: Accepted
- **Date**: 2026-12-24

## Context
Scaling RxGuard from a curated 16-drug clinical stress-test catalog to the full US FDA NDC catalog (~139k raw records → ~24k clinical drugs, ~111k products, ~211k NDC packages) plus international catalogs (Health Canada DPD, UK NHS dm+d, EU EMA) introduces three major engineering and clinical-safety challenges:
1. **Clinical safety gap ("Mapped ≠ Clinically Screened")**: Ingesting tens of thousands of catalog drugs without exhaustive commercial CDS rules creates a hazard where a drug resolves cleanly (`unmapped_inputs: []`) yet has no curated DDI/dosing/allergy/PGx rules, potentially causing false reassurance.
2. **Database & ETL scaling**: Cross-table `LEFT JOIN + DISTINCT + OR` searches, per-request rule-table scans, row-by-row `INSERT`s, and unindexed top-level FK cascade deletes degrade sharply above 100k products.
3. **Licensing & extensibility**: Public sources (openFDA, DailyMed, FDA UNII, Health Canada DPD, NHS dm+d, EMA, open CPIC, public non-restricted RxNorm SABs) are commercial-safe, while licensed commercial rule vendors (FDB, Medi-Span, DrugBank) should plug in cleanly without rewriting domain engines.

## Decision
1. **Explicit CDS Coverage Transparency**: Classify every substance with `cds_coverage` (`full` | `partial` | `catalog_only`) and emit `unscreened_medications` + `coverage_summary` on all CDS responses, setting `incomplete_evaluation: true` whenever any resolved medication lacks full clinical screening.
2. **Scale-Hardened Read & Write Path**:
   - Denormalized `clinical_drugs.search_document` + `search_vector_all` with single-table GIN `BitmapOr` scans.
   - Per-version in-memory immutable CDS `ruleCache` (`internal/app/rule_cache.go`).
   - Paginated `/v1/drugs/{id}/products`, opt-in `include=monograph`, stable `/v1/drugs/rxcui/{rxcui}`, and batched `GetPackagesByProductIDs`.
   - O(1) streaming bulk extractors + `pgx.CopyFrom` bulk loaders + structured JSONL quarantine (`etl_rejects.jsonl`) + atomic leaf-to-root snapshot pruning.
3. **Cross-Border Reconciliation & Pluggable Rule Providers**:
   - Reconcile US, CA, GB, and EU products onto shared canonical `clinical_drugs` via `NormalizeDosageFormFamily` + normalized UCUM strengths.
   - Define `RulePackLoader` (`YAMLRulePackLoader`, `CPICTableRuleLoader`, `CompositeRuleLoader`) behind a 25-check ETL Clinical Verification Gate.

## Consequences
- Zero breaking changes on `/v1/*` and `/fhir/r4/*` routes.
- Full 139k-record US openFDA NDC archive ingests, passes 25/25 verification checks, and publishes atomically while maintaining `< 45 ms` p95 latency on `regimen-review` and `< 40 ms` p95 on fuzzy search across 24,285 clinical drugs.
- Catalog-only drugs never silently masquerade as clinically verified safe.

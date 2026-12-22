# ADR-007: Hybrid "Clinical Rules-as-Code" Engine

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
NIH retired the public RxNav Drug Interaction API in January 2024, and commercial clinical knowledge feeds (First Databank, Medi-Span, Lexicomp, DrugBank commercial) carry restrictive paid licenses unsuitable for an open portfolio repository.

## Decision
Combine automated ingestion of legally open public datasets (RxNorm public SABs, OpenFDA, DailyMed SPL, WHO ATC, CPIC, Health Canada DPD) with **Git-versioned, pharmacist-curated YAML clinical rule packs** (`data/clinical_rules/{ddi,dosing,allergy,pgx}`), each carrying explicit rationale and primary PubMed/DailyMed/CPIC citations, gated by an automated **ETL Clinical Verification Gate** (`cmd/etl seed --verify --publish`) before snapshot promotion.

## Consequences
- 100% legally clean, auditable via `git blame`, and verified against golden clinical safety tests on every dataset build.
- Transparent, citation-backed outputs aligned with non-device rule-based CDS principles.

# ADR-003: Stateless PHI-Free Boundary & Transparent Rule-Based CDS

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Mixing e-prescribing or patient records (PHI) into a drug reference API triggers HIPAA BAA, DEA EPCS, and heavy compliance scope. Black-box recommendations without rationale also raise clinical safety and regulatory risks.

## Decision
- RxGuard is strictly **stateless and PHI-free**: CDS endpoints accept anonymous clinical parameters (`age_years`, `weight_kg`, `height_cm`, `serum_creatinine_mg_dl`, drug codes) and **never** store or log clinical request bodies.
- CDS outputs follow transparent, rule-based principles: every alert includes severity, directionality (`precipitant`/`object`), calculation formula used, management rationale, primary citations, `dataset_version`, and explicit `unmapped_inputs`.

## Consequences
- Zero silent failures on unrecognized drug codes.
- Reproducible clinical audits tied to immutable `dataset_version` snapshots.

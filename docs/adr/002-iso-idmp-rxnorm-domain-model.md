# ADR-002: ISO IDMP / RxNorm Layered Drug Model

- **Status**: Accepted
- **Date**: 2026-12-21

## Context
Modeling `formulations.drug_id -> drugs.drug_id` (1:N) fails on multi-ingredient combination products (e.g., Amoxicillin/Clavulanate) and cannot distinguish active chemical moieties from salt/ester forms (e.g., Amlodipine besylate 6.9 mg expressed as Amlodipine base 5 mg).

## Decision
Adopt a 4-layer model inspired by ISO IDMP and RxNorm:
1. `substances` (with `parent_moiety_id` for salt-to-base links)
2. `clinical_drugs` ↔ `clinical_drug_ingredients` (M:N with UCUM numerator/denominator + `basis_of_strength_substance_id`)
3. `products` (country-scoped brand/manufacturer/regulatory metadata + PLLR monograph sections)
4. `product_packages` (`NDC`, `DIN`, `GTIN`) + `external_codes` crosswalk.

## Consequences
- Accurately models combination products, basis of strength, and multi-country products mapped to shared canonical moieties.
- Enables deterministic product-to-ingredient resolution before running DDI, dosing, and allergy rules.

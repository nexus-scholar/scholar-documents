# FRD-0004 — Evidence anchoring and researcher verification

**Status** — Phase A defines source return. Phase C describes proposed AI-assisted review. Phase D records future verification questions. Only the foundation is needed for the first local PDF workflow.

## Phase A — Return to the source

An excerpt identifies a location in a particular document. A scientific claim is a separate interpretation that may need several excerpts. A researcher must be able to inspect the original page even when an optional engine is unavailable.

| ID | Required information | Verification behavior |
|---|---|---|
| E-01 | Digest of exact document bytes and authorized document reference | Recheck the digest before reopening. A changed or missing source prevents verified return. Never substitute a similar title or file name. |
| E-02 | One-based physical page, optional printed label, ordered regions, coordinate origin, units, rotation and crop box | Resolve against the rendered physical page. A printed page label can be absent or repeated. Multi-page selections keep separate regions for each page. |
| E-03 | Exact selected text where available, page-local occurrence or range, surrounding context and region | Disambiguate repeated phrases. For a graphical region allow selection without machine-readable text. A page-only fallback must say that precise highlighting failed. |
| E-04 | Processing run, engine and model versions, profile, extraction revision, text layer, transformations, warnings and visibility status | Preserve the original selection when processing changes. Do not interpret old offsets against a new extraction. Any proposed replacement locator requires review. |

The library returns source locations and diagnostic information. Nexus Scholar checks workspace access, stores durable selections and associations, and owns approval history. Processing the same PDF in two workspaces grants no cross-workspace access.

**Acceptance examples**

- Select the second of two identical phrases, restart and return to the second occurrence on a rotated page. Zoom must preserve the intended region.
- Insert a cover sheet into a copy of the file. Opening the saved locator against the copy must report a different document even if the quote is unchanged.
- Attempt to use text present only in a hidden layer. Flag the visibility problem and withhold verified status. A reviewer can inspect the original page.
- With the optional add-on removed, reopen the original page using the base engine. Preserve the original engine attribution and disclose any missing precision.

## Phase C — Assisted review and evidence matrix

Nexus Scholar defines the eligible studies, review protocol, extraction fields and researcher permissions. Scholar Documents supplies page-linked material. Neither an LLM nor a remote service is required to capture or inspect an excerpt.

1. The reviewer chooses a question and scope, from one paper to a defined collection. Show documents and pages omitted because of permissions, failures or unavailable text.
2. Optional assistance proposes an answer or matrix entry with supporting and contradictory passages. Clearly distinguish an exact quotation, paraphrase and inference. Unsupported claims stay unresolved. No result means only that the examined material yielded no support.
3. For each proposed measurement preserve study and report references, method, dataset, comparison, metric, value, units, conditions and locators where applicable. Keep multiple reports of a study distinct to prevent double-counting.
4. The reviewer opens the source and can accept, edit, reject or defer the proposal. Edits retain the original suggestion. Record actor, time, decision, supporting locators and relevant protocol revision. Preserve assistance provenance where used. Reprocessing cannot silently revise an accepted observation.
5. Export approved observations with traceable references. Separate unresolved items and conflicting reports. Never include an AI suggestion in an approved synthesis solely because a model supplied a citation.

**Example.** A table reports 94.7% for one model and 91.2% for another. A proposal that preserves both numbers but swaps their row labels fails verification. The reviewer needs the highlighted cells, row labels, column heading, units and dataset context. If those associations are missing, return the table region for inspection.

Before enabling remote assistance, require explicit authorization for the destination and material shared. Treat PDF text as untrusted content. Embedded instructions cannot initiate tools, transmit documents or approve a claim.

**Evaluation.** Compare manual and assisted review on matched tasks. Measure time to verified observation, wrong-source citations, unsupported accepted claims, missed contradictions and correction effort. Use independent human review. Preserve negative findings and evaluate each task separately.

## Phase D — Future trust checks

Explore corrections and retractions, funding and conflict disclosures, data and code availability, citation support and protocol-specific risk-of-bias questions. Record the source, lookup date, coverage and uncertainty of each check. A failed lookup or missing disclosure is unknown. External lookups require a separate authorized integration. Researchers retain the final judgment.

See [FRD-0001](FRD-0001-product-vision.md) for project boundaries and [FRD-0003](FRD-0003-scientific-structure.md) for scientific object requirements.

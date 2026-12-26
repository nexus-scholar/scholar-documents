# FRD-0003 — Scientific document structure

**Status** — Phase B evaluation plan. Begin after [Phase A](FRD-0002-local-pdf-workflow.md) can reliably reopen evidence. Each capability needs its own acceptance decision. The optional Layout package does not imply support for every task below.

## Researcher workflow

A reviewer opens a paper at Methods, finds a named dataset, follows a reference to a table and checks the original caption, headings and footnotes. The reviewer can switch between the proposed reading order and the rendered page. If two engines disagree, preserve both outputs under their own profiles and show the uncertainty.

## Capability inventory

| ID | Candidate capability | What must be preserved or tested |
|---|---|---|
| B-01 | Title, authors, publication metadata and sections | Link each proposed field or heading to a source span. Keep PDF metadata, visible text and provider metadata distinguishable. Report conflicting DOI or title values without overwriting the bibliographic record. |
| B-02 | Multi-column reading order | Preserve page and region identifiers. Test columns, footnotes, repeating headers, captions spanning columns and continuations across pages. Flag ambiguous order. |
| B-03 | Figures and captions | Return a region, figure label, caption and explicit association where supported. Keep panel labels. A caption alone cannot establish a plotted value. |
| B-04 | Tables | Link each proposed cell to the table, row and column headers, units, footnotes and source region. Test merged cells, repeated headers, split tables and missing values. If relationships are uncertain, expose the region for review. |
| B-05 | References and in-text citations | Keep raw reference text and its location alongside parsed fields. Distinguish a citation mention, a reference entry and a resolved publication. Ambiguous links stay unresolved. |
| B-06 | Scientific quantities and equations | Preserve signs, decimal separators, uncertainty, exponents, Greek letters, subscripts and units. Show the original region when transcription is unreliable. Never infer mathematical equivalence from matching digits. |
| B-07 | Optional OCR | Evaluate scanned and mixed pages separately. Preserve the original image, OCR language and engine revision. Identify OCR-derived text and prevent duplicate hits from overlapping text layers. Unsupported regions remain inspectable. |

Every derived object must resolve to one or more [source locators](FRD-0004-evidence-verification.md). A model-generated heading or inferred association must be distinguishable from text printed on the page.

## First experiment and delivery checks

Evaluate B-02 first. Compare the default native PDFium output and the optional bundled PyMuPDF Layout component on identical bytes and page ranges. Include conventional two-column papers, full-width headings, blank pages and deliberately alternating text objects. Keep an independent set of previously unseen layouts. Assess reading order against human-labelled regions. Report uncertainty and disagreements separately from ordering errors.

For each subsequent capability, define the target and acceptable error limits before evaluation. Measure heading and caption associations, exact table cell-to-header alignment, citation-link correctness, symbol and unit errors, and OCR omissions as applicable. Record timing, peak memory, package size and hardware separately. A result from an easier task cannot qualify another feature.

Before shipping the optional component, verify the [IDR-0001 delivery requirements](IDR-0001-pdf-foundation.md) and these regressions.

1. A six-page request yields six individually validated page outcomes. Reject a success response containing only page four, duplicate page identifiers or substituted pages.
2. Install a clean package without duplicate archive entries. Confirm the private runtime and models load with empty caches and networking blocked. No system Python or Docker is required.
3. Exercise missing, disabled, incompatible, interrupted and restored add-ons after a successful run. The base remains usable. A failed run exposes neither stale results nor partial output as complete.
4. Preserve the original base result. A researcher must be able to tell which engine supplied each passage and return to the same physical source.

## Deferred candidates

Docling and GROBID remain comparison options for specific structure and reference tasks. Introducing another runtime requires measured improvement on the intended task and a review of deployment, maintenance and distribution constraints. Chart digitization, general formula interpretation and automatic scientific conclusions require separate proposals.

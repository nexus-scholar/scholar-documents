# IDR-0001 — PDF foundation and delivery plan

**Implementation Decision Record ·** Accepted for planning by Mouadh. DOC-A1 is authorized. Later stages remain subject to review.

## Decision

Build Scholar Documents around a Go core with native PDFium as the default PDF engine. Start with a local PDF foundation that returns reviewable, page-linked evidence. Use the selective visibility filtering evaluated in DOC-01.3 as the starting design, with raw extraction retained and filtering outcomes recorded. Windows is the first deployment target.

Offer PyMuPDF Layout as an optional, isolated add-on for advanced layout analysis. Bundle its private Python runtime, packages, models and native dependencies. The Go application launches it locally only when requested. Researchers must not need to install Python, Docker, Go, a compiler or configure PATH. MuPDF remains an evaluation reference and alternative, subject to its licensing terms. The decision does not approve a product license or distribution terms.

The two existing documents in this directory are historical planning snapshots. Their proposed architecture and migration details are not automatically requirements for this decision.

## Evidence and limits

The private DOC-01.3 study tested native PDFium filtering on 42 earlier disagreement pages, 20 held-out pages and six controlled pages. The targeted tests removed all 14 previously observed hidden markers, corrected both known wrong-page result sequences, retained all 53 previously checked numerical tokens and introduced no additional misses among 62 selected visible probes. The improved PDFium path recovered 36 of 42 selected regression probes and 19 of 20 held-out probes. Seven misses remain.

The Windows PDFium prototype reproduced the Linux filtered output on all 15 targeted regression pages and all six synthetic pages. It loaded PDFium from its test installation, rendered six pages and handled a controlled Unicode path. The corrected Layout package produced all six page sections and ordered the controlled columns correctly. These are small, targeted tests, not a general accuracy guarantee. Human review is pending. Equation character mappings, complex tables, image-only content and reading order remain known risks.

The PDFium base prototype was smaller than the MuPDF prototype, but their timing workloads differed. Windows testing used isolated directories and offline environment settings. Network traffic was not blocked or monitored and no clean machine was tested. The prototypes are not release installers.

## Responsibilities and boundaries

- **Nexus Scholar application** presents document selection, processing status, source pages and evidence to the researcher. It owns document-to-study associations, durable review storage, screening decisions and researcher approval of evidence. Extracted passages remain suggestions until verified.
- **Scholar Corpus** parses bibliographic records and supplies grouping and candidate evidence. Attaching a PDF must never merge records or change study membership.
- **Scholar Discovery** supplies bibliographic metadata, source identifiers and access leads. A URL does not establish file identity or permission to reuse it. Automated acquisition is outside this plan.
- **Scholar Documents** verifies input bytes, extracts and renders pages, records processing provenance and returns source-locatable results. The application supplies the authorized local document. The library has no dependency on application storage.

The initial flow is local input → verify document identity → process each physical page → record raw and filtered text, geometry, engine settings and warnings → present a selected passage with its source page. Optional Layout runs as a separate local process and returns a separately identified result. It does not silently replace the base result.

## Evidence identity and visibility

Identify the source by a cryptographic hash of the exact PDF bytes. Record the physical page number using a documented one-based convention, along with any printed page label when available. An evidence locator must bind the document hash, physical page, extraction revision and profile, text occurrence, and page geometry. Record the coordinate origin, units, crop box and rotation needed to transform geometry into the displayed page. Repeated text requires an explicit occurrence or region. Reopening must verify the source hash before presenting a highlight, and the researcher must be able to inspect the original rendered page.

The DOC-01.3 approach identifies candidate hidden text objects and compares PDFium renders with and without those objects. Treat filtering as a measured aid, not proof of visibility or scientific correctness. Preserve raw text and filter decisions, flag uncertain or overlapping content, and do not silently discard useful OCR layers. Pixel comparison can miss visually redundant text and cannot establish equation meaning or table relationships.

## Failure and privacy behavior

Report encrypted PDFs requiring a password, damaged or unsupported files, extraction errors, cancellation, and pages without usable text as distinct states. Identify scanned or mixed pages where detectable; do not claim OCR or infer missing text. Preserve successful page results when another page fails, with explicit partial status. A missing, disabled, incompatible or failed Layout add-on must leave base processing available and explain the fallback.

Keep inputs, extracted text, rendered pages, model inference and diagnostics local by default. Do not transmit document content or identifying metadata without an explicitly authorized feature. Scope outputs and temporary files to the user and run. Create results in a new run directory and publish each validated result atomically with its completion status. A failed add-on must not expose a previous run as current or present a partial file as complete. Define retention and cleanup behavior before implementation.

## Phased plan and acceptance gates

**A — PDF foundation.** After authorization, define the narrow Go/PDFium interface, page identity and result states. Implement local text extraction, rendering, selective filtering, source geometry and explicit fallback. Establish versioned lawful public or synthetic fixtures and independent visual ground truth before adding capabilities. Preserve the 14 marker and two wrong-page sequences as regression checks using authorized private fixtures where available.

Accept A only when tests verify exact source hash and physical page, repeated-text occurrence, crop and rotation transforms, page rendering and return to the visible passage. Measure both hidden content retained and visible content lost. Check scientific numbers, signs, units, equations and table associations against independently verified references. Exercise blank, scanned, mixed, encrypted, damaged and cancelled cases. Flag ambiguity and disclose unsupported behavior. Verify filtering does not silently destroy useful OCR text.

**B — Scientific document processing.** After A meets its gates, evaluate optional Layout for reading order and other approved scientific tasks. Compare it with the base on identical bytes and pages, with independent references and explicit per-page coverage. Treat tables, OCR, equation interpretation and broader workflows as separately evaluated capabilities, not implied deliverables of the add-on.

Accept optional Layout only when missing, disabled, broken and restored cases retain a working base and clear status, each run is isolated, stale and partial outputs cannot be mistaken for success, and every requested page is accounted for. The corrected prototype processed six pages, but its archive contained duplicate script entries. Produce a clean package with a single verified entry and test its contents.

For Windows delivery, require an actual clean Windows x64 environment, a fresh user profile and independently enforced or monitored offline first launch. Install and launch the base without external runtimes or PATH changes, then install, exercise, disable, restore and remove the add-on. Verify bundled DLL and model provenance, loaded paths, Unicode and spaced paths, clean removal of the test installation, and no changes to unrelated software. Measure package size, cold start, processing time and memory. Inventory all redistribution notices and resolve licensing before release. Failures or untested conditions block the corresponding acceptance claim.

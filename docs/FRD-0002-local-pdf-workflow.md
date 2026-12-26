# FRD-0002 — Local PDF workflow

**Status** — Phase A specification. Applies to the Go and native PDFium foundation in [IDR-0001](IDR-0001-pdf-foundation.md). DOC-A1 only is authorized.

## A1 — One document

| ID | Required behavior | Acceptance example |
|---|---|---|
| A-01 | Accept an authorized local PDF without modifying it. Identify the exact bytes by SHA-256, capture byte length and verify the input remains consistent throughout processing. | Identical files under different names have the same digest. A changed file at the same path invalidates the previous selection. |
| A-02 | Validate that the engine can open and enumerate the document. Distinguish password required, damaged, unsupported, unavailable and resource limit exceeded. | A renamed non-PDF, encrypted fixture and small valid PDF yield distinct, accurate outcomes. File size alone cannot determine validity. |
| A-03 | Preserve every one-based physical page slot, dimensions, rotation, crop box and printed label when available. Support explicit page ranges. | A blank page between two text pages stays in place. Selecting pages 3–5 returns only those physical pages. Invalid ranges fail explicitly. |
| A-04 | Render pages and expose text regions. Keep raw extraction separate from visibility-filtered search text. Record engine build, filter revision, settings and warnings. | A clipped editorial marker stays out of normal search. A supported visible passage remains searchable. Uncertain overlap is flagged. |
| A-05 | Provide literal in-document search with predictable case and whitespace handling. Map normalized matches back to original text and geometry. | Two equal phrases on one page yield separate results. Switching pages and reopening each match restores its own highlight. |
| A-06 | Return a selectable passage or page region with the [FRD-0004 locator](FRD-0004-evidence-verification.md). The caller can display surrounding content without rerunning a search. | A rotated or cropped page highlights the intended passage at different zoom levels. An unlocatable quote remains unverified. |

Search must disclose which pages were searchable. When text is unavailable, provide the rendered page where possible and explain the limitation. Distinguish zero matches on fully searched pages from incomplete coverage. Preserve exact scientific notation in the source representation even when a normalized search view is used. Never silently fabricate missing symbols.

## A2 — Collections and recovery

- **A-07.** Accept a file selection or an explicitly selected folder. Make recursion visible, avoid directory loops and report skipped entries. Keep independent import references for byte-identical files. Offer reuse of verified processing results without combining bibliographic studies.
- **A-08.** Bound processing time, memory, page count, pixel area and parallel work. Honor cancellation. Report per-file and per-page progress and failures. One malformed input must not stop unrelated files.
- **A-09.** On resume, reuse only completed, validated results with the same source digest, request scope and processing profile. Retry missing or failed work. An engine or filter change produces a separate revision.
- **A-10.** Isolate each run. Validate page coverage and output integrity before atomic publication. A failed write, cancellation or crash cannot replace the last completed result or present it as the new result. The application controls durable retention. Scratch cleanup must be limited to the owning run.

## Required outcomes

Every requested page must have a result or explicit reason for omission. Report text available, blank, image-only, mixed or uncertain content, and rendering or extraction failure separately where detectable. An empty text string alone does not prove a blank page.

A complete run accounts for every requested page. A partial run identifies failed or unprocessed pages and retains usable pages. A failed or cancelled run must be clearly labelled even when it preserves individual results. File existence, text length and process exit status alone cannot establish success.

## Acceptance before delivery

1. Use controlled fixtures for repeated text, Unicode paths, empty and image-only pages, broken inputs, hidden content, crop and rotation. Exercise cancellation and interrupted writes. Verify that original file hashes remain unchanged.
2. Recheck the two wrong-page sequences and 14 hidden markers privately where authorized. Compare independently annotated visible passages on fresh documents. Report both missed visible text and retained hidden text, with denominators by cohort. Never place private papers or extracted passages in Git.
3. Test a fresh Windows x64 user with networking blocked, no development runtimes and no add-on. Open from the graphical picker, search, reopen a passage, restart and uninstall. Check that no unrelated files or settings change.
4. Require exact page and occurrence return for every supported controlled locator. Treat any silent wrong-source return, false success or stale result as a blocker. Document unsupported cases and obtain review of broader fidelity results before claiming support.

OCR, layout inference and AI assistance are outside the base dependency set. [FRD-0003](FRD-0003-scientific-structure.md) defines their evaluation boundaries.

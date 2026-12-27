# DOC-A1 — First development milestone

**Goal** — A researcher can find a visible passage in one local PDF, save its location, close the document and reopen the exact highlighted passage offline.

**Status** — The v0.1.0 source baseline supports developer evaluation. Scientific fidelity and clean offline deployment remain open. Follow the [engineering workflow](../AGENTS.md). Keep progress in the relevant pull request.

## Work in this order

1. **Set up once.** Review the initial file list for private data. Establish the independent GitHub repository and documentation baseline. Keep contribution instructions in the README. As soon as there is runnable Go code, have Windows CI check formatting, run tests and vet, and exercise the pinned native PDFium build.
2. **Start with a failing example.** Create a small synthetic PDF with a phrase repeated twice, a blank page and clipped text. Specify the expected physical page and second occurrence independently of the extractor. Keep private papers and their outputs out of Git.
3. **Build the smallest usable Go API.** Let the example drive how callers open and inspect a file, render a page, search visible text and resolve a saved location. Keep PDFium details internal. Add public types only when a caller needs them.
4. **Prove the whole journey.** Close the file, discard in-memory state and reopen using only the file and saved locator. Render the highlighted region for inspection. A small runnable example is enough. A new application UI is unnecessary.
5. **Review before expanding.** Run the checks below. Record the tested build, elapsed time, peak memory where available, failures and unsupported cases in the PR. Use the results to choose the next task.

## Acceptance checks

- The second occurrence reopens on the correct physical page and region, including on a rotated or cropped page. Blank and image-only pages retain their positions.
- Known hidden text stays out of visible search. The visible control remains searchable. Flag uncertain matches and incomplete page coverage.
- Replacing the PDF at the same path invalidates the locator. Missing, encrypted and damaged inputs produce distinct outcomes. A failed run cannot return an earlier result as current.
- A reviewer can run the example offline without Python, Docker, a model or a Nexus workspace.

Use [A-01 through A-06](FRD-0002-local-pdf-workflow.md) and [E-01 through E-04](FRD-0004-evidence-verification.md) for the full behavioral contract. The [engine decision](IDR-0001-pdf-foundation.md) covers later packaging and release checks.

## v0.1.0 evaluation

The Windows x64 source baseline covers a single-document Go library and the [local example](../cmd/doc-a1/README.md). It includes no DLL, installer or optional layout engine. The example saves the second exact match. The library exposes individual matches for caller selection. Keep the original PDF, saved locator and rendered pages private.

### Verification

The code at `21005bf` was tested with Go 1.27.5 and the pinned PDFium build documented in the example. Native tests, race tests and vet passed. With a restricted PATH and the DLL beside the example, two separate processes selected and reopened the second occurrence on rotated page 3 of a synthetic PDF under a Unicode path. This used a development machine. A clean Windows profile with independently blocked or monitored networking remains untested.

A private local evaluation selected 365 distinct papers with extractable text using PyMuPDF. The sample fell short of the 500-paper target and favors text-bearing documents. The results describe up to three sampled pages per paper. They cannot estimate success for arbitrary PDFs, scans or complete papers.

| Check | Observation |
| --- | --- |
| Open and source integrity | All 365 opened. All originals and copies retained their initial hashes. |
| Exact queries chosen from reference text | 1,082 of 1,091 page searches returned a match. Eight hit the 500-candidate visibility limit and one reported ambiguous overlap. All nine failures reproduced across five papers. |
| Reopen and render in fresh processes | 726 of 726 saved locations produced highlights. This tests repeatability. No human labels were available for these papers. |
| Repeated phrases | All 20 second selections reopened and overlapped reference text. One occurrence comparison remained ambiguous. |
| Numbers with units | 14 of 15 pilot strings matched. One was absent from both raw and filtered PDFium text. Reference agreement cannot establish scientific accuracy. |
| Per-process elapsed time | Median 0.239 s, 95th percentile 0.798 s, maximum 18.534 s including startup, open and sampled searches. Peak observed memory was 392.4 MiB at 100 ms sampling. No observed crashes, timeouts or memory-limit stops. |

### Adoption limits

Check coverage, page failures and warnings before using a result. Never infer absence from an incomplete search. Verify signs, units, equations, table associations, OCR layers and ambiguous highlights on the original page. The locator records the requested page range and extraction profile. It does not authenticate selection history.

Search cancellation is available for the whole document. Range searches have no context parameter. Source checks reread the file. Treat the API and saved locator format as evolving. Broader validation, physical deployment and redistribution review remain separate milestones.

## Stop here

Keep each change small enough to review on its own. If a change neither advances the example nor prevents a demonstrated failure, defer it. Fix a reproduced defect with a regression test. Avoid extra frameworks, engine abstractions, services and parallel tracking documents.

Stop after the single-document demonstration and review. Batch processing, Python Layout, OCR, structured extraction, AI, application integration and installer work remain in the [roadmap](FRD-0001-product-vision.md).

# DOC-A1 — First development milestone

**Goal** — A researcher can find a visible passage in one local PDF, save its location, close the document and reopen the exact highlighted passage offline.

**Status** — Active. Follow the [engineering workflow](../AGENTS.md). Keep progress in the relevant pull request.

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

## Stop here

Keep each change small enough to review on its own. If a change neither advances the example nor prevents a demonstrated failure, defer it. Fix a reproduced defect with a regression test. Avoid extra frameworks, engine abstractions, services and parallel tracking documents.

Stop after the single-document demonstration and review. Batch processing, Python Layout, OCR, structured extraction, AI, application integration and installer work remain in the [roadmap](FRD-0001-product-vision.md).

# Scholar Documents

Scholar Documents is a planned tool for researchers who need to inspect scientific PDFs and trace evidence back to its source. It is part of the Nexus Scholar project and is designed to keep researchers in control of how they interpret and verify their materials.

**Project status:** The first PDF foundation milestone is in development. There is no production release or supported installer yet. The capabilities described below are goals, not features available for use today.

## What it aims to help with

Scientific documents can make it difficult to return from a search result or extracted passage to the exact place where it appears. Scholar Documents aims to help researchers work with local PDFs, find relevant passages and check them against the original pages.

A first workflow would look like this:

1. Open a local PDF and search for a passage.
2. Select the intended occurrence and save its source location.
3. Reopen the document later and inspect the highlighted passage on its original page.

The design preserves the distinction between extracted text and evidence a researcher has checked. Scanned pages, complex layouts, tables and mathematical notation can require additional processing or human interpretation. A search with incomplete text coverage cannot establish that a passage is absent.

## Direction

The initial focus is an offline PDF foundation for Windows. The accepted plan uses a Go core and native PDFium. An optional, separately bundled PyMuPDF Layout add-on is planned for advanced layout analysis. Later work may explore scientific document structure and researcher-assisted evidence review.

Scholar Documents is intended to work alongside Nexus Scholar, Scholar Corpus and Scholar Discovery. Their integration boundaries remain a subject of design and review.

## Project documents

The specifications describe intended behavior and decisions. They do not imply that later milestones are implemented.

- [Product vision and roadmap](docs/FRD-0001-product-vision.md)
- [Local PDF workflow](docs/FRD-0002-local-pdf-workflow.md)
- [Scientific document structure](docs/FRD-0003-scientific-structure.md)
- [Evidence and researcher verification](docs/FRD-0004-evidence-verification.md)
- [PDF foundation decision](docs/IDR-0001-pdf-foundation.md)
- [First development milestone](docs/DOC-A1-pdf-foundation.md)

Contributors can find the development and review workflow in [AGENTS.md](AGENTS.md).

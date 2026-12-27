# Scholar Documents

Scholar Documents helps researchers return to the page behind a quotation. Search a local scientific PDF, save the exact passage and reopen the highlighted region to check the source.

**v0.1.0 development baseline** · Windows x64 · Go library and command-line example

This source release is for developers evaluating the PDF workflow. It requires a separately supplied PDFium DLL. A graphical reader, installer and bundled runtime are outside this release.

## Try the evidence workflow

1. Follow the [Windows example](cmd/doc-a1/README.md) to build the tool and generate a synthetic paper with a repeated phrase.
2. Save the second occurrence. The locator records the source fingerprint, physical page, character positions, surrounding text, geometry and extraction details.
3. Close the program. Reopen the saved passage in a new process and compare the highlighted page with the text. Changes to the source bytes invalidate the locator.

The Go library also supports page ranges, cancellation and partial results. Inspect coverage and warnings before interpreting a search. Scans can have no searchable text, and complex clipping or unusual glyphs can hide or distort a match.

A matching locator links text to a PDF. It cannot prove who selected the passage or whether a researcher verified the claim. Keep locator files and rendered pages private.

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

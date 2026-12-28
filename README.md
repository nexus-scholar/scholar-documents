# Scholar Documents

Scholar Documents helps researchers return to the page behind a quotation. Search a local scientific PDF, save the exact passage and reopen the highlighted region to check the source.

**v0.2.0 development preview** · Windows x64 · Go library and command-line example

This source release is for developers evaluating the PDF workflow. It requires a separately supplied PDFium DLL. A graphical reader, installer and bundled runtime are outside this release.

## Try the evidence workflow

1. Follow the [Windows example](cmd/doc-a1/README.md) to build the tool and generate a synthetic paper with a repeated phrase.
2. Save the second occurrence. The locator records the source fingerprint, physical page, character positions, surrounding text, geometry and extraction details.
3. Close the program. Reopen the saved passage in a new process and compare the highlighted page with the text. Changes to the source bytes invalidate the locator.

The Go library also supports page ranges, cancellation and partial results. Inspect coverage and warnings before interpreting a search. Scans can have no searchable text, and complex clipping or unusual glyphs can hide or distort a match.

Text outside the visible crop is filtered conservatively. Text near crop boundaries can remain uncertain, so check it on the rendered page. The current filter is v7. Saved v6 text locators are revalidated when reopened; older revisions are unsupported.

The development API also supports saving a manually marked page rectangle and reopening it as a highlight, including on image-only pages. See the [Windows example](cmd/doc-a1/README.md) for coordinates and limitations.

A matching locator links text to a PDF. It cannot prove who selected the passage or whether a researcher verified the claim. Keep locator files and rendered pages private.

## Requirements and limits

Use Go 1.27.5 and the Windows x64 PDFium build identified in the [example](cmd/doc-a1/README.md). Search is exact and case-sensitive. The library exposes raw and filtered text, physical page numbers, saved locations and page-level errors.

See the [release notes](https://github.com/nexus-scholar/scholar-documents/releases) for the evaluation scope and known limitations.

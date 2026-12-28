# Scholar Documents

Scholar Documents helps researchers return to the page behind a quotation. Search local scientific PDFs, save the exact passage and reopen the highlighted region to check the source.

**Windows x64** · Go library and command-line example

The offline workflow requires a separately supplied PDFium DLL. Read the [Go integration guide](integration.md) for the supported operations, experimental features and recovery rules. No installer or runtime binaries are bundled.

## Try the evidence workflow

1. Follow the [Windows example](cmd/doc-a1/README.md) to build the tool and generate a synthetic paper with a repeated phrase.
2. Save the second occurrence. The locator records the source fingerprint, physical page, character positions, surrounding text, geometry and extraction details.
3. Close the program. Reopen the saved passage in a new process and compare the highlighted page with the text. Changes to the source bytes invalidate the locator.

To search several files or a folder offline, try the [collection example](collection.md). Identical copies share matches while retaining their own paths. Review file outcomes and retry incomplete selections.

[Rank passages by keyword](ranking.md) when words may appear in a different order. Inspect the matching terms and reopen an individual occurrence on its original page.

[Follow a numbered citation](citations.md) from a passage to its suggested bibliography entry. Reopen the exact marker and entry opening on their original pages to check the association.

[Inspect a multilingual page](evidence.md) and compare a French, Arabic or English passage with its source. Optional local OCR can suggest words on scanned or mixed pages.

The Go library supports page ranges, cancellation and partial results. Check `Complete` before interpreting a search. On `ErrPartial`, usable matches remain available. Inspect `Failures` for pages that failed and `Issues` for possible omissions on processed pages. A missing match on an incomplete search cannot establish absence. Scans may have no searchable text.

The development API also supports saving a manually marked page rectangle and reopening it as a highlight, including on image-only pages. See the [Windows example](cmd/doc-a1/README.md) for coordinates and limitations.

A matching locator links text to a PDF. It cannot prove who selected the passage or whether a researcher verified the claim. Keep locator files and rendered pages private.

## Requirements and limits

Use Go 1.27.5 and the Windows x64 PDFium build identified in the [example](cmd/doc-a1/README.md). Literal search is exact and case-sensitive. Optional keyword ranking compares lowercase tokens. The library exposes raw and filtered text, physical page numbers, saved locations and page-level errors.

See the [release notes](https://github.com/nexus-scholar/scholar-documents/releases) for the evaluation scope and known limitations.

Experimental Go APIs suggest [table regions and measurements](table-review.md) on partially ruled or borderless pages and [cells in complete grids](ruled-tables.md). Check each value and its headers on the original page.

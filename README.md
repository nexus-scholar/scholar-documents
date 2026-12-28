# Scholar Documents

Scholar Documents helps researchers return to the page behind a quotation. Search a local scientific PDF, save the exact passage and reopen the highlighted region to check the source.

**Development preview** · Windows x64 · Go library and command-line example

This source release is for developers evaluating the PDF workflow. It requires a separately supplied PDFium DLL. A graphical reader, installer and bundled runtime are outside this release.

## Try the evidence workflow

1. Follow the [Windows example](cmd/doc-a1/README.md) to build the tool and generate a synthetic paper with a repeated phrase.
2. Save the second occurrence. The locator records the source fingerprint, physical page, character positions, surrounding text, geometry and extraction details.
3. Close the program. Reopen the saved passage in a new process and compare the highlighted page with the text. Changes to the source bytes invalidate the locator.

The Go library supports page ranges, cancellation and partial results. Check `Complete` before interpreting a search. On `ErrPartial`, usable matches remain available. Inspect `Failures` for pages that failed and `Issues` for possible omissions on processed pages. A missing match on an incomplete search cannot establish absence. Scans may have no searchable text.

The development API also supports saving a manually marked page rectangle and reopening it as a highlight, including on image-only pages. See the [Windows example](cmd/doc-a1/README.md) for coordinates and limitations.

A matching locator links text to a PDF. It cannot prove who selected the passage or whether a researcher verified the claim. Keep locator files and rendered pages private.

## Requirements and limits

Use Go 1.27.5 and the Windows x64 PDFium build identified in the [example](cmd/doc-a1/README.md). Search is exact and case-sensitive. The library exposes raw and filtered text, physical page numbers, saved locations and page-level errors.

See the [release notes](https://github.com/nexus-scholar/scholar-documents/releases) for the evaluation scope and known limitations.

## Check a two-column page

In Go, call `doc.SuggestReadingOrder(ctx, page)` with a one-based physical page. On `ErrPartial`, inspect `Issues` and the processed `Page`. No order is suggested across unresolved omissions. On success, `Page` keeps the original extraction. Each suggested line in `Lines` is a separate locator you can pass to `Reopen`. Its character indices and surrounding context refer to the original page text. Search order stays unchanged.

This experimental suggestion looks for two left-to-right prose columns with a gutter near the page center. It can retain a spanning heading and separated margin labels. When PDFium emits U+0002 at a geometric line break, the line preserves the original character and includes a warning. Check the rendered page before relying on the order.

The library withholds the entire suggestion if the default 800-pixel render would exceed the height limit or any line would lose its highlight. It also checks that render for repeated horizontal rules across the middle third of the page. Faint, broken or absent rules can leave a prose table indistinguishable from columns. Expect frequent abstentions, including on rotated pages and pages with omitted text, unsupported control characters or scripts such as Arabic. When `Lines` is empty, see `Reason`.

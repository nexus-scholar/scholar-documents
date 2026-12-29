# Integrate local PDF evidence on Windows x64

Use the Go package `github.com/nexus-scholar/scholar-documents` for application code. Pin the module revision and PDFium build. See the [Windows setup and smoke test](cmd/doc-a1/README.md) for the toolchain, DLL checksum and deployment checks.

## What callers can depend on

| Surface | Contract |
|---|---|
| Core Go library | `Open`, `Close`, `PageCount`, `PageInfo`, `Render`, exact `Search`, `SearchPages`, `SearchContext`, `SearchCollection` and `RetryPaths`. Check coverage and per-file outcomes. |
| Source return | Persist a complete `Locator` or `VisualLocator`. Use `Reopen` to revalidate a native text selection at 800 px, or call `RenderHighlight` directly on an open document for an image. Width variants accept 1–2,400 pixels, subject to the height and geometry limits. Use `MarkRegion` and `RenderRegionAtWidth` for manual regions in PDF coordinates. |
| [On-screen selection](page-frames.md) | Use `RenderPageAtWidth`, `MarkPixels` and `Project` with the latest frame from that open document. Use the actual raster bounds. Save only the `VisualLocator` and obtain a fresh frame after reopening. |
| [Region review (beta)](region-review.md) | `ReviewRegions` returns manual canvases and optional local ONNX table and figure proposals. Inspect each page status. Preserve the original report separately from a corrected `VisualLocator`. |
| Experimental interpretation | Ranked passage scores, segmentation, citations, table suggestions, multilingual inspection and OCR predictions may change. Preserve the exact source record alongside any suggestion. |
| Example CLI | `doc-a1` demonstrates the Go workflows. Pin its build for automation. Human diagnostics, example command syntax and report JSON are outside the durable locator contract. |

Use named fields for options. Call `Close` on each successful open. Never copy a document value. Keep source paths absolute, accessible and authorized. Native page work is serialized in-process. Cancellation is cooperative between native calls and file checks. Run bounded jobs outside the UI thread.

## Select and return

A host maps its own report ID to one or more authorized paths. Retain the document digest, the full locator JSON, run coverage and the reviewer's decision separately. One digest can correspond to several source paths. It cannot identify a study or authenticate a decision. Keep paths, extracts, JSON and images private.

```go
// The caller supplies an authorized path and a decoded native locator.
func highlight(path string, saved documents.Locator) (image.Image, error) {
    doc, err := documents.Open(path)
    if err != nil {
        return nil, err
    }
    defer doc.Close()
    return doc.RenderHighlight(saved)
}
```

The source page is one-based. Native indices refer to PDFium characters on that page, not UTF-8 byte positions. Keep exact text, indices, context, visibility, geometry and provenance together. Store the original JSON without rounding coordinates or converting digests. The historical ordinal is display metadata. Reopen checks the saved range without searching for another occurrence. A different engine digest or incompatible filter revision requires a separate review. Retain the original record.

Source return checks correspondence to the PDF. Editable records cannot prove who selected a passage. Check the rendered page for clipping, direction, signs, units and context. **Even a literal Arabic hit can cover only part of a word after reopening.** Mark the full region manually when needed. Optional OCR remains unverified and can miss or alter a signed measurement. See [language and scan limits](evidence.md).

## Recover without publishing stale evidence

- Use `errors.Is` with the exported errors. On `ErrSourceChanged`, restore an identical copy or start a new selection. A missing or unreadable path has its own filesystem error. Do not substitute a similar passage. A file can change between checks, so validate again at use.
- On `ErrPartial`, display retained hits with their coverage warnings. On `ErrAllPagesFailed`, no requested page was processed. A collection uses `ErrPartial` even if every file failed. Inspect `Files`, `Failures`, `Issues` and `NoTextPages` before interpreting a miss. Use [collection retry](collection.md) on the in-memory result. Never combine separate search runs as one snapshot.
- On cancellation discard hits. For engine, input, resource or rendering errors, address the reported cause and start a new attempt. Keep the PDF available for manual inspection.
- The CLI writes reports to stdout and diagnostics to stderr. A nonzero exit can include useful partial JSON or a complete report followed by a failed export. Require exit zero and the requested **new** output. Never consume an old file after failure. Reopen commands accept locator files up to 8 MiB. A text selection too small for the default render may still be usable via the Go width variant.

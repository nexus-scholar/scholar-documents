# Search and reopen a PDF passage on Windows

This Windows-only prototype requires a compatible native PDFium DLL. A built executable looks for `pdfium.dll` in its own directory. For development, `SCHOLAR_PDFIUM_DLL` can instead specify an absolute DLL path. Relative overrides are rejected. The tests have been exercised with the Windows x64 PDFium 161.0.8216.0 binary from pypdfium2 5.16.1. The binary is not included in this repository. Its SHA-256 is `8ce04d95762c702e1ca4ad22dc32cb3fbc196db80d77dfc9b5682059cb127eaa`. Provisioning and redistribution require separate review.

To create the synthetic fixture outside the repository, set `DOC_TEST_PDF` to the desired output path and run `go test -count=1 ./...`. The generated file contains an image-only page, a blank page and a rotated, cropped page with two repeated passages and clipped text. The test fixture is generated from source in this repository.

Developers can build the example with `go build -o doc-a1.exe ./cmd/doc-a1`, then put the tested `pdfium.dll` beside that executable. The built executable does not need Go, Python or Docker to run. Invoke `doc-a1.exe select <pdf> <phrase> <locator.json>` to save the second matching occurrence, then `doc-a1.exe reopen <pdf> <locator.json> <highlight.png>` in a new process to verify the document hash and render the stored region. The output path must be new. The command creates a temporary file and publishes it with an exclusive hard link, which requires hard-link support on the destination filesystem. The locator contains the selected text. Keep it and the rendered page private when processing real research material.

For multiple files and folders, see [collection search](../../collection.md) for selection, retry, cancellation and JSON output.

To rank passages across local papers and reopen a matched word, try the [keyword ranking example](../../ranking.md).

For native multilingual text and optional local OCR on a single page, see the [evidence walkthrough](../../evidence.md).

For numbered references, [follow a citation](../../citations.md) from a collection hit to two source highlights.

For a manually marked region, including an image-only page, run `doc-a1.exe mark <pdf> <physical-page> <left> <bottom> <right> <top> <region.json>`, then `doc-a1.exe reopen-region <pdf> <region.json> <highlight.png> [width]` in a new process. Coordinates are PDF page user-space units with a bottom-left origin and must lie inside the effective page bounds. The saved region binds source bytes, page, engine, crop and rotation. It contains no transcription and its editable fields do not authenticate the selector. Visually check the resulting highlight.

The record is unauthenticated. Editing its page number to another page with the same bounds and rotation can produce a valid highlight on that other page. Keep the saved record trustworthy and check the page shown.

Visual records use a required schema and reject missing or null geometry. Rendered pages have a maximum height of 10,000 pixels. For a tall page that exceeds it, choose a lower output width. A very small region can collapse at the requested resolution; choose a larger render width within the limits or select a larger region.

The executable and DLL have been exercised in an isolated local directory with a restricted environment. A clean Windows machine with enforced network isolation has not yet been tested. This is a development example, not a packaged installer.

Search uses exact, case-sensitive text. Occurrences are ordered by physical page, descending PDF-coordinate bottom and ascending left coordinate. This geometric order can differ from reading order. The v6 filter compares rasters with groups of candidate objects disabled and checks the combined omissions at two scales. Unchanged pixels do not prove that a particular glyph is invisible.

For top-level fill-only objects with one supported rectangular clip, v6 also omits characters whose boxes fall outside the clip by more than half a page unit. Paint can extend beyond those boxes. When this rule alone omits text, search reports the unresolved range. Stroked text, curved or compound clips and nested forms are outside this rule. A reserved U+FFFC boundary prevents matches across omissions. Queries containing it are unsupported. Raw text remains available for review and may include hidden or OCR layers.

Matches involving candidate objects are marked `uncertain`, including partially clipped text. Other matches are `not-verified`. Neither label asserts scientific accuracy. Overlapping text, image-based OCR, unusual clipping and scientific glyph mappings require review against the rendered source.

Reopening checks the source hash, page, engine, profile, selected character indices, exact text, surrounding context, geometry and visibility without searching for the passage again. It inspects the saved page's text layer and repeats the visibility check. New contexts extend up to 16 filtered characters on each side and stop before an unresolved omission. Reopening rejects a saved selection or context that crosses such an omission. Unaffected v6 locators keep their historical provenance. `CropBox` stores the intersection of the inherited media and crop boxes. `HistoricalOrdinal` is unverified display metadata.

These checks establish correspondence to the PDF. They do not authenticate who selected a passage or detect a coherent substitution of one genuine passage for another. Locators from earlier filter revisions are rejected rather than silently reinterpreted. Pages exceeding 500 candidate objects or a document exceeding 256 MiB return an error. Ordinary search stays native-only. Verify visibility on the rendered page. No installer is included.

The Go API's `SearchPages` accepts an inclusive, one-based physical-page range. Check `errors.Is(err, documents.ErrPartial)` before discarding results. Even one processed page with an unresolved omission returns `ErrPartial`, sets `Complete=false` and retains usable matches. `Failures` lists unprocessed pages. `Issues` gives the physical page, source and engine digests, filter revision, reason and zero-based PDFium character range `[Start, End)` in the raw layer. These are not byte offsets. Retry a failed page with a new range request.

`ErrAllPagesFailed` means no requested page was processed. A source change or read failure invalidates the whole run. The example prints failures and issues and withholds the second-occurrence locator on any incomplete search because missing text could change its ordinal.

Each search records a local run identifier, coverage of the requested inclusive physical page range, document page count, engine binary digest, extraction profile, text layer, transformations and warnings. The known test DLL's digest maps to its recorded PDFium version; other DLL versions are reported as unknown. The base uses no model. Locators carry the run description and visibility status, but this editable metadata is explicitly unauthenticated. Older compatible locators without run metadata can still be reopened and are not silently assigned new provenance.

`PageInfo` and each successful page result include one-based physical identity, PDFium's effective visible bounds, rotation, dimensions in PDFium page units and any available PDF page label. Physical scale is unverified. A non-default /UserUnit can make these dimensions differ from physical points. The PDF label is document metadata and may differ from a number visibly printed on the page. Missing or invalid labels do not establish what is printed. An empty text layer remains uncertain rather than being classified as blank or image-only.

Missing inputs use the standard file-not-found error. `ErrPasswordRequired`, `ErrUnsupported`, `ErrDamaged`, `ErrResourceLimit` and `ErrEngineUnavailable` distinguish the tested input states. The example does not prompt for passwords.

The Go API's `SearchContext` accepts cancellation and discards results when cancellation is observed. It checks cancellation while waiting for the engine and between page and visibility operations. An in-progress native PDFium call or source verification must finish before cancellation can return. The command's output publication keeps the final path absent until a fully written temporary file is linked. A forced process termination before publication can leave that temporary file behind; automatic recovery and cleanup are not implemented.

Source checks during processing compare the complete file byte-for-byte with the pinned input snapshot. Opening and reopening retain SHA-256 document identity. The source is not locked: as with the previous streamed-hash checks, a modification and restoration entirely between checks cannot be observed. Each page check still reads the complete file, so large multi-page documents can incur substantial I/O.

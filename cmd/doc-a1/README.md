# Search and reopen a PDF passage on Windows

## Build and check an offline setup

Use Go 1.27.5 on Windows x64. Provision the pinned modules from `go.mod` and `go.sum` with `go mod download` while connected, or use a prefilled trusted module cache. Supply the Windows x64 PDFium 161.0.8216.0 DLL from [pypdfium2 5.16.1](https://pypi.org/project/pypdfium2/5.16.1/#files). The DLL is separate from this repository. Set `SCHOLAR_PDFIUM_DLL` to its absolute path in a fresh PowerShell session.

Run from the module root. The following checks the file digest before use, disables module fetching, builds without a C compiler and exercises the actual executable. It creates a private temporary folder. Use a new folder for every run.

```powershell
$ErrorActionPreference = 'Stop'
$dll = $env:SCHOLAR_PDFIUM_DLL
$pin = '8ce04d95762c702e1ca4ad22dc32cb3fbc196db80d77dfc9b5682059cb127eaa'
if (!$dll -or (Get-FileHash -LiteralPath $dll -Algorithm SHA256).Hash -ne $pin) {
    throw 'Supply the pinned PDFium DLL'
}
$env:GOTOOLCHAIN = 'local'
$env:GOWORK = 'off'
$env:GOPROXY = 'off'
$env:CGO_ENABLED = '0'
go mod verify
if ($LASTEXITCODE) { throw 'Check the module cache' }
$demo = New-Item -ItemType Directory -Path (Join-Path $env:TEMP ([guid]::NewGuid()))
$tool = Join-Path $demo 'doc-a1.exe'
go build -mod=readonly -trimpath -buildvcs=false -o $tool ./cmd/doc-a1
if ($LASTEXITCODE) { throw 'Build failed' }
$env:DOC_TEST_CLI = $tool
try {
    go test -count=1 -run '^TestPortableResearchWorkflow$' -v .
    if ($LASTEXITCODE) { throw 'Workflow check failed' }
} finally { Remove-Item Env:DOC_TEST_CLI }
```

The test launches fresh processes with a restricted environment. It checks a missing DLL, adjacent DLL discovery, repeated text, aliases, ranking, inspection, citations, partial results, retry, source changes and PNG return. This does not establish network isolation or compatibility with every clean Windows machine.

For local use, keep the trusted `pdfium.dll` beside the executable or use the absolute override. The override takes precedence. The library initializes once per process. Restart after changing the DLL. The base runtime needs no Go, Python, Docker or OCR. No installer or binaries are distributed here. Before distributing a build, review Go and module notices and include the PDFium and dependency licenses for the exact binary as described in [the supplier's license notes](https://pypi.org/project/pypdfium2/5.16.1/#user-content-licensing). Review any optional OCR runtime, DLLs and language data separately.

## Save the second occurrence

In the same session, create an original fixture with an image-only page, a blank page and a rotated, cropped page containing repeated and clipped text.

```powershell
$pdf = Join-Path $demo 'study.pdf'
$env:DOC_TEST_PDF = $pdf
try {
    go test -run '^TestVisibleSecondOccurrenceReopens$' -count=1 .
    if ($LASTEXITCODE) { throw 'Fixture failed' }
} finally { Remove-Item Env:DOC_TEST_PDF }
& $tool select $pdf 'stable result' "$demo\hit.json"
if ($LASTEXITCODE) { throw 'Selection failed' }
& $tool reopen $pdf "$demo\hit.json" "$demo\highlight.png"
if ($LASTEXITCODE) { throw 'Reopen failed' }
Get-Item "$demo\highlight.png"
```

Inspect physical page 3. Use new output names on a filesystem that supports hard links. Keep locators and rendered pages private. See the [Go integration and recovery guide](../../integration.md) for error handling, compatibility and retry rules.

For multiple files and folders, see [collection search](../../collection.md) for selection, retry, cancellation and JSON output.

For a collection hit or an image-only page, [inspect local region proposals](../../region-review.md) with `regions`, correct a rectangle with `save-region` and return with `reopen-region`. The guide includes a synthetic paper, portable setup and manual operation without ONNX.

To rank passages across local papers and reopen a matched word, try the [keyword ranking example](../../ranking.md).

For native multilingual text and optional local OCR on a single page, see the [evidence walkthrough](../../evidence.md).

For numbered references, [follow a citation](../../citations.md) from a collection hit to two source highlights.

For a manually marked region, including an image-only page, run `doc-a1.exe mark <pdf> <physical-page> <left> <bottom> <right> <top> <region.json>`, then `doc-a1.exe reopen-region <pdf> <region.json> <highlight.png> [width]` in a new process. Coordinates are PDF page user-space units with a bottom-left origin and must lie inside the effective page bounds. The saved region binds source bytes, page, engine, crop and rotation. It contains no transcription and its editable fields do not authenticate the selector. Visually check the resulting highlight.

The record is unauthenticated. Editing its page number to another page with the same bounds and rotation can produce a valid highlight on that other page. Keep the saved record trustworthy and check the page shown.

Visual records use a required schema and reject missing or null geometry. Rendered pages have a maximum height of 10,000 pixels. For a tall page that exceeds it, choose a lower output width. A very small region can collapse at the requested resolution; choose a larger render width within the limits or select a larger region.

## Coverage and recovery

Search uses exact, case-sensitive text. Occurrences are ordered by physical page, descending PDF-coordinate bottom and ascending left coordinate. This geometric order can differ from reading order. The v6 filter compares rasters with groups of candidate objects disabled and checks the combined omissions at two scales. Unchanged pixels do not prove that a particular glyph is invisible.

For top-level fill-only objects with one supported rectangular clip, v6 also omits characters whose boxes fall outside the clip by more than half a page unit. Paint can extend beyond those boxes. When this rule alone omits text, search reports the unresolved range. Stroked text, curved or compound clips and nested forms are outside this rule. A reserved U+FFFC boundary prevents matches across omissions. Queries containing it are unsupported. Raw text remains available for review and may include hidden or OCR layers.

Matches involving candidate objects are marked `uncertain`, including partially clipped text. Other matches are `not-verified`. Neither label asserts scientific accuracy. Overlapping text, image-based OCR, unusual clipping and scientific glyph mappings require review against the rendered source.

Reopening checks the source hash, page, engine, profile, selected character indices, exact text, surrounding context, geometry and visibility without searching for the passage again. It inspects the saved page's text layer and repeats the visibility check. New contexts extend up to 16 filtered characters on each side and stop before an unresolved omission. Reopening rejects a saved selection or context that crosses such an omission. Unaffected v6 locators keep their historical provenance. `CropBox` stores the intersection of the inherited media and crop boxes. `HistoricalOrdinal` is unverified display metadata.

These checks establish correspondence to the PDF. They do not authenticate who selected a passage or detect a coherent substitution of one genuine passage for another. Locators from earlier filter revisions are rejected rather than silently reinterpreted. Pages exceeding 500 candidate objects or a document exceeding 256 MiB return an error. Ordinary search stays native-only. Verify visibility on the rendered page. No installer is included.

The Go API's `SearchPages` accepts an inclusive, one-based physical-page range. Check `errors.Is(err, documents.ErrPartial)` before discarding results. Even one processed page with an unresolved omission returns `ErrPartial`, sets `Complete=false` and retains usable matches. `Failures` lists unprocessed pages. `Issues` gives the physical page, source and engine digests, filter revision, reason and zero-based PDFium character range `[Start, End)` in the raw layer. These are not byte offsets. Retry a failed page with a new range request.

`ErrAllPagesFailed` means no requested page was processed. A source change or read failure invalidates the whole run. The example prints failures and issues and withholds the second-occurrence locator on any incomplete search because missing text could change its ordinal.

Each search records a local run identifier, coverage of the requested inclusive physical page range, document page count, engine binary digest, extraction profile, text layer, transformations and warnings. The known test DLL's digest maps to its recorded PDFium version; other DLL versions are reported as unknown. The base uses no model. Locators carry the run description and visibility status, but this editable metadata is explicitly unauthenticated. Older compatible locators without run metadata can still be reopened and are not silently assigned new provenance.

`PageInfo` and each successful page result include one-based physical identity, PDFium's effective visible bounds, rotation, dimensions in PDFium page units and any available PDF page label. Physical scale is unverified. A non-default /UserUnit can make these dimensions differ from physical points. The PDF label is document metadata and may differ from a number visibly printed on the page. Missing or invalid labels do not establish what is printed. An empty text layer remains uncertain rather than being classified as blank or image-only.

Missing inputs use the standard file-not-found error. `ErrSourceChanged` identifies a detected mismatch with the original bytes. `ErrPasswordRequired`, `ErrUnsupported`, `ErrDamaged`, `ErrResourceLimit` and `ErrEngineUnavailable` distinguish the tested input states. The example does not prompt for passwords.

The Go API's `SearchContext` accepts cancellation and discards results when cancellation is observed. It checks cancellation while waiting for the engine and between page and visibility operations. An in-progress native PDFium call or source verification must finish before cancellation can return. The command's output publication keeps the final path absent until a fully written temporary file is linked. A forced process termination before publication can leave that temporary file behind; automatic recovery and cleanup are not implemented.

Source checks during processing compare the complete file byte-for-byte with the pinned input snapshot. Opening and reopening retain SHA-256 document identity. The source remains unlocked. A modification and restoration entirely between checks cannot be observed. Each page check still reads the complete file, so large multi-page documents can incur substantial I/O.

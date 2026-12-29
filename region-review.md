# Check a reported result on the original page

**Windows x64 beta.** Find a passage, inspect the whole page, and save a rectangle you can return to later. Manual selection works with PDFium alone. The optional CPU detector proposes table and figure locations. It supplies no transcription, caption association or scientific interpretation.

## Try it on an original synthetic paper

Follow [Build and check an offline setup](cmd/doc-a1/README.md#build-and-check-an-offline-setup) first. Keep the same PowerShell session, `$demo` and `$tool`. In the module root, generate an example with a caption, ruled grid, units and footnote. The second page has a vector bar chart. Keep the example outputs outside the repository.

```powershell
$paper = Join-Path $demo 'trial.pdf'
$env:DOC_REGION_PDF = $paper
try {
    go test -count=1 -run '^TestReviewRegions$' .
    if ($LASTEXITCODE -or !(Test-Path -LiteralPath $paper)) { throw 'Fixture failed' }
} finally { Remove-Item Env:DOC_REGION_PDF }

$hit = Join-Path $demo 'passage.json'
& $tool collection -save $hit -file 1 -match 1 'Measured response' $paper
if ($LASTEXITCODE) { throw 'Check collection coverage' }
```

For your own [collection](collection.md), first inspect the report without `-save`. Supply the file and match positions from a complete search. Use the PDF at that file position for the following commands. A keyword or literal hit is only a starting point. Check the physical page and paper version.

**Manual review** works now. For suggestions, set up the [optional resources](#portable-onnx-resources) and use the second command instead. Use a fresh output directory name for each run.

```powershell
$review = Join-Path $demo 'manual'
& $tool regions -hit $hit $paper $review
if ($LASTEXITCODE) { throw 'Review failed' }
```

```powershell
$review = Join-Path $demo 'assisted'
& $tool regions -hit $hit -runtime $env:DOC_TEST_ORT -model $env:DOC_TEST_MODEL $paper $review
if ($LASTEXITCODE) { throw 'Check both resources or retry manually' }
```

Use `-page 1` in place of `-hit $hit` to inspect a specific physical page, including a scan. The hit route rechecks the passage against the PDF. It does not infer that a nearby object supports it.

Page numbers are positive decimals. For example, `-page 010` selects page ten. Empty detector settings are errors. Omit both flags for manual review. The command rechecks the source after preparing the images and before publishing the folder.

Open `page.png` for the untouched page and `hit.png` for the passage when supplied. Compare `proposals.png`, when enabled, with the original. Labels show a one-based index, proposed kind and model score. Overlapping labels can obscure content. Check `review.json` for every box and full precision. **The detector can label this example grid as a figure.** A confident score can accompany a wrong label or a box that leaves out the units.

## Save and return

Inspect the column headings, signs, units and footnote. Choose a box on the untouched 800-pixel-wide page. Coordinates are integer pixels from its top left, with right and bottom edges excluded. Use actual image coordinates even when a viewer scales the picture. These example coordinates include context around the synthetic grid.

```powershell
$record = Join-Path $review 'review.json'
$region = Join-Path $demo 'checked.json'
& $tool save-region $paper $record '55,90,750,525' $region
if ($LASTEXITCODE) { throw 'Check the page and rectangle' }

# A new process. No model or ONNX Runtime is required.
& $tool reopen-region $paper $region "$demo\zoom.png" 1600
if ($LASTEXITCODE) { throw 'Cannot verify this source and selection' }
```

To keep proposal 1 unchanged, replace the coordinate string with `1` after checking the overlay. Use a new output name. The original report remains available after correction. Keep the full `VisualLocator`, report, PDF reference and any passage locator together in private storage. Save your explanation, correction history and review decision separately. Compare against another paper with its own locator. Leave ambiguous values unresolved.

Reopening checks the exact PDF digest, engine, page, crop, rotation and region. A changed source requires a new review or an identical copy of the original. Editable records cannot authenticate the selection or detect a coherent replacement. Verify the highlighted page visually. See [page frames](page-frames.md) for zoom limits and [recovery rules](integration.md#recover-without-publishing-stale-evidence).

## Portable ONNX resources

The base consists of the built CLI and [pinned PDFium](cmd/doc-a1/README.md) beside it. You can keep both optional files in a separate, trusted local directory. Provision them independently before going offline. The program never downloads models or invokes Python. The wheel below is a ZIP source for one native DLL. No wheel installation is required.

| File | Source | SHA-256 |
|---|---|---|
| `onnxruntime.dll` | [ONNX Runtime 1.30.0](https://pypi.org/project/onnxruntime/1.30.0/#files), `onnxruntime/capi/onnxruntime.dll` from `onnxruntime-1.30.0-cp314-cp314-win_amd64.whl` | `dfffcbfc0ac2942efeb9fce8205d0f9af25f51397f72a66e7d2578d9af699442` |
| `pp_doclayout_s.onnx` | [PP-DocLayout-S ONNX export](https://huggingface.co/stefanj0/PP-DocLayout-S-ONNX/tree/7e851b9e5ad66613d7318a3213ab3336ebe0a514), revision `7e851b9e5ad66613d7318a3213ab3336ebe0a514` | `33688dbee1c23e34b81777e97cb428eb40f24b242c02b5f623484959e830aec8` |

Verify the wheel SHA-256 `3bdd1752a8502ac1a7ccc6e878d16db6943df574d54ed7f01058a6806ae05be4` before extracting. Use a new directory and reject duplicate entries. With the two verified files in a folder named `detector` under `$demo`, run the checks below. The CLI receives paths only through its explicit flags. The tests use the environment variables directly.

```powershell
$env:DOC_TEST_ORT = (Resolve-Path "$demo\detector\onnxruntime.dll").Path
$env:DOC_TEST_MODEL = (Resolve-Path "$demo\detector\pp_doclayout_s.onnx").Path
$env:DOC_TEST_CLI = $tool
go test -count=1 -v -run '^Test(ONNXRegions|PortableResearchWorkflow)$' .
if ($LASTEXITCODE) { throw 'Check native resources and system dependencies' }
```

The loader checks both file digests before inference and restricts DLL dependency lookup to Windows system components. A missing dependency can prevent loading. An unavailable or failed detector makes the CLI exit nonzero without publishing a review folder. Retry with both options omitted. Existing directories and locators are never replaced. An interrupted write can leave a private temporary directory. Always require a successful command and fresh output.

The tests exercise restricted-process launch on a development machine. They do not establish clean-machine compatibility or enforce network isolation. No runtime, weights or redistribution permission are included. Before packaging, review the exact PDFium and Go dependency notices, the wheel's `LICENSE` and `ThirdPartyNotices.txt`, and the terms for both the export and [upstream model](https://huggingface.co/PaddlePaddle/PP-DocLayout-S).

## Go workflow

Start with an authorized PDF and a saved native `documents.Locator` from `SearchCollection`. This example accepts a corrected rectangle in the returned page's pixel space. In a reader, display the raster and proposals before asking for the rectangle. Use `documents.RegionOptions{}` for manual mode or set `Runtime` and `Model` to absolute local paths.

```go
if _, err := doc.RenderHighlight(hit); err != nil {
    return err
}
report, err := doc.ReviewRegions(ctx, hit.Page, hit.Page, opts)
if err != nil && !errors.Is(err, documents.ErrPartial) {
    return err
}
page := report.Pages[0]
if page.Canvas == nil {
    return errors.New(page.Reason)
}
raster, frame, err := doc.RenderPageAtWidth(page.Page, page.Size.X)
if err != nil {
    return err
}
// Your UI shows page.Status, page.Reason and the unverified proposals.
pixels := chooseRectangle(raster, page)
saved, err := doc.MarkPixels(frame, pixels)
if err != nil {
    return err
}
// Store saved separately. Later, use a freshly opened document.
highlight, err := reopened.RenderRegionAtWidth(saved, 1600)
```

To use an unchanged proposal, check `doc.Project(frame, proposal.Source)` and keep `proposal.Source`. For other zooms, project each locator onto the current frame. Never reuse pixels from another frame.

`ReviewRegions` accepts an inclusive range of 1–64 physical pages per call. It serializes native work and creates one CPU session per enabled call. Check `Complete` and every page status. `disabled` means manual mode and `proposed` means inference completed, possibly with zero boxes. `unavailable` and `failed` retain the manual canvas. `render-error` has no canvas. `ErrPartial` retains usable pages, and `ErrAllPagesFailed` means nothing rendered. Cancellation is cooperative between native operations. Cancellation and failed source checks discard results. A miss cannot prove absence.

The profile records the requested provider, revision, hashes, threshold and preprocessing. PDFium renders upright at width 800. The detector uses bilinear RGB at 480 × 480, channel-first normalization and separate height and width scales. It shows table label 8 and figure labels 1 and 18 at scores of at least 0.50. Coordinates round outward and clip to the frame. Each box must map back to the same displayed pixels. No table reconstruction, OCR or transcription is involved.

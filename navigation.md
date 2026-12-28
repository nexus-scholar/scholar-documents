# Navigate a scientific page

Use [the Windows setup](cmd/doc-a1/README.md) and set `SCHOLAR_PDFIUM_DLL` to the trusted DLL. This example creates an original synthetic page with a section heading, interleaved columns, an image and its caption. Run it in PowerShell from the module root.

```powershell
$demo = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $demo | Out-Null
$env:DOC_NAV_PDF = "$demo\study.pdf"
go test -count=1 -run TestNavigationExample .
Remove-Item Env:DOC_NAV_PDF
go build -o "$demo\doc-a1.exe" ./cmd/doc-a1
$nav = & "$demo\doc-a1.exe" navigate "$demo\study.pdf" 3 | ConvertFrom-Json
$nav.Lines | Select-Object Kind, Column, @{Name='Text'; Expression={$_.Source.Text}}
$nav.Order
& "$demo\doc-a1.exe" navigate "$demo\study.pdf" 3 line 1 "$demo\heading.json" | Out-Null
& "$demo\doc-a1.exe" reopen "$demo\study.pdf" "$demo\heading.json" "$demo\heading.png"
& "$demo\doc-a1.exe" navigate "$demo\study.pdf" 3 figure 1 "$demo\image.json" | Out-Null
& "$demo\doc-a1.exe" reopen-region "$demo\study.pdf" "$demo\image.json" "$demo\image.png" 1600
```

Inspect the two PNGs on the original physical page. Use new output names. Reports and locators contain source text or identifying metadata. Keep them private.

## Interpret the result

`doc.NavigatePage(ctx, page)` leaves search and extraction order unchanged. Page and all references start at one. The CLI writes a JSON report to stdout. On exit 0, `suggested` means an order is available and `abstained` means it is empty. Check `OrderReason`. Either can have useful section or image links. On exit 1, `partial` corresponds to `ErrPartial` with unresolved visibility `Issues` and no navigation proposals. `error` indicates an execution or selection failure. Check errors before using or saving output.

- `Lines` holds exact, contiguous fragments in filtered source order, including repeated passages. Line breaks, large gaps and unavailable geometry can separate fragments. A fragment marked `section` is a candidate heading. A `caption` is the anchor line only. The following text stays separate even for a multiline caption.
- `Order` contains distinct one-based indices into `Lines` for a supported subset of prose, left column first and then right. Read `Lines[id-1].Source` for each index. **Column zero means excluded.** Review those lines separately. Short lines, titles, interrupted passages and notes can be missing from the suggestion. Never join adjacent entries into a quotation.
- `Figures` lists candidate raster images. A nonzero `Caption` refers to a line in `Lines`, independent of `Order`. Zero with a reason means no unique association was made. Check the page for missing, shared or competing captions.
- Use `line N` or `figure N` to save the indicated array entry. Reopen text with `Reopen` or `RenderHighlight`, images with `RenderRegionAtWidth`. Locators bind the original bytes, engine, page and geometry. They cannot verify an inferred heading, order or caption association.

## Limits

This experimental view targets upright, left-to-right prose in two separated columns. A detached running header, footer or margin rule can be left outside the proposed passage. Check `Warnings` for excluded out-of-crop fragments. Unsupported scripts in the passage, spanning text and repeated rules near the prose can block ordering. Tables and notes can still resemble prose. Section cues cover common English headings and conspicuous numbered or uppercase text. Figure detection checks visible changes from individual top-level raster objects at 800 pixels. A logo or background can qualify. Small, nested or vector illustrations can be missed. Linking requires one nearby, aligned label below the image. Competing anchors above or below, shared labels and intervening text can block a link. Even a unique suggestion may point to the wrong caption. No OCR, cross-page links or citation resolution are performed.

The page must fit the default 800-pixel render with a maximum height of 10,000 pixels. Navigation limits include 100,000 filtered characters, 2,048 line fragments and 50,000 page objects. More than 12 eligible images withholds figure suggestions. A missing suggestion never establishes absence.

# Check a multilingual page on Windows

Use the [Windows setup](cmd/doc-a1/README.md) for Go and PDFium. The example below creates an image-only page and a second copy with a searchable French heading. Use fresh output names. Keep the JSON and images private.

```powershell
go build -o doc-a1.exe ./cmd/doc-a1
$dir = New-Item -ItemType Directory -Path (Join-Path $env:TEMP ([guid]::NewGuid()))
$pdf = Join-Path $dir 'example.pdf'
$env:DOC_EVIDENCE_PDF = $pdf
go test -count=1 -run '^TestEvidenceWalkthrough$' .
Remove-Item Env:DOC_EVIDENCE_PDF
.\doc-a1.exe evidence $pdf 1
.\doc-a1.exe evidence -hit 1 -save "$dir\heading.json" $pdf 2 "Résultat"
.\doc-a1.exe reopen $pdf "$dir\heading.json" "$dir\heading.png"
```

Omit the query to inspect the physical page. The default returns filtered native text and never runs OCR. A PDF may already contain a transcript. `PageKind` combines usable filtered text and top-level image objects. A logo can make a page `mixed`. Nested images, outlines and hidden transcripts make this a hint about composition, not proof of how a page was created.

## Add local recognition

Supply a trusted local Tesseract 5 executable, its DLLs and a directory of trained data. Set `$exe` and `$data` to the absolute executable and model directory paths. This example requires `fra.traineddata` and `eng.traineddata`. Nothing is installed or downloaded by the command. Only use trusted runtimes and models. The process runs with your permissions and receives the rendered page on standard input.

```powershell
.\doc-a1.exe evidence -ocr $exe -data $data -lang fra+eng $pdf 2 control
.\doc-a1.exe evidence -ocr $exe -data $data -lang fra+eng -hit 2 -save "$dir\word.json" $pdf 2 control
.\doc-a1.exe reopen-ocr $pdf "$dir\word.json" "$dir\word.png" 1600
```

Check `Hits` before selecting a one-based position. Recognition can vary. Use `reopen` for a native hit and `reopen-ocr` for a prediction. The latter checks the saved record, PDF bytes, page geometry and PDFium build, then highlights the original image without running OCR. The checksum detects accidental changes. It cannot authenticate a record or verify the predicted text.

**Check scientific measurements on the original page.** OCR can find a nearby word while missing a minus sign, changing a decimal or exponent, reversing digits, or separating a value from its unit. Neither segmentation mode reliably preserves a complete signed measurement. A successful reopen confirms the saved location. Compare the entire value, sign and unit with the page before quoting them. If the highlight covers only part of a measurement, inspect the surrounding image.

## Interpret results

- `evidence [-nfc] [-ocr exe -data dir -lang ara+fra+eng [-block]] [-hit N -save new.json] <pdf> <page> [literal]` writes JSON. A missing requested engine or model, failed recognition or unresolved native omissions produce incomplete coverage, exit 1 and no locator export. Inspect `Issues`, `Warnings` and `OCR.Reason`. Completion describes processing only.
- Native hits follow filtered PDF order. Exact search preserves case, accents, diacritics, signs, decimal separators, digit scripts and units. Optional `-nfc` compares canonically equivalent forms while returning original text. No transliteration or general bidirectional reconstruction is performed.
- Arabic search follows the extracted character order. If the PDF stores glyphs in visual order, a word typed in logical order can miss. Inspect the rendered page. The tool never guesses a reversed spelling or changes digit order.
- **Arabic highlights:** A literal Arabic match may highlight only part of the word, even after reopening. Check the whole word on the original page. If the highlight is too narrow, mark the full region manually.
- Choose distinct languages from `ara`, `fra`, `eng` in recognition order. Automatic page segmentation is the default. Use `-block` only for a single uniform block. OCR matches consecutive whole words separated by one space on one recognition line. Overlapping native boxes suppress predictions and break phrases. Misaligned boxes can hide useful predictions or leave duplicates. Recognition confidence cannot establish accuracy.
- OCR records include the executable version and hash, ordered languages and model hashes, segmentation mode, raster size, word boxes and confidences. The raster is 1,600 pixels wide and at most 5,000 high. The process has a 60-second deadline. Output is bounded to 4 MiB and 8,192 words.

In Go use `doc.InspectEvidence(ctx, page, query, documents.EvidenceOptions{})`. Set `OCR` to a `*documents.TesseractOptions` to opt in. Keep the report on `documents.ErrPartial`. For a completed OCR hit, call `report.OCRLocator(n)` and later `doc.RenderOCRAtWidth(locator, 1600)`. Existing collection and ranked searches stay native-only.

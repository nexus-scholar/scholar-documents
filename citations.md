# Follow a numbered citation on Windows

Find a passage in a [collection](collection.md), inspect a repeated citation in that PDF and highlight its numbered bibliography opening. This developer preview uses local PDFium. A link is a suggestion. Read both pages before relying on it.

## Try it in PowerShell

Follow the [Windows setup](cmd/doc-a1/README.md), set `SCHOLAR_PDFIUM_DLL` and run from the module root. The test writes an original two-page paper to a new directory. The second mention of `[2]` points to the second entry on the next page.

```powershell
$demo = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $demo | Out-Null
$pdf = "$demo\study.pdf"
$env:DOC_CITATION_PDF = $pdf
try {
    go test -run '^TestCitationsWalkthrough$' -count=1 .
    if ($LASTEXITCODE) { throw 'Fixture failed' }
} finally { Remove-Item Env:DOC_CITATION_PDF }
$tool = "$demo\doc-a1.exe"
go build -o $tool ./cmd/doc-a1
if ($LASTEXITCODE) { throw 'Build failed' }

$hits = & $tool collection "measured a response" $demo | ConvertFrom-Json
if ($LASTEXITCODE -or !$hits.Complete) { throw 'Check collection coverage' }
$hits.Documents[0].Matches | Format-Table Page, Text, ContextAfter
$report = & $tool citations $pdf | ConvertFrom-Json
if ($LASTEXITCODE -or !$report.Complete) { throw 'Check citation coverage' }
$report.Mentions | Format-Table Number, Status, Reference, Reason
$mention = $report.Mentions[1]
if (!$mention.Reference) { throw 'No suggested reference' }
$report.References[$mention.Reference - 1].Source | Format-Table Page, Text

& $tool citations $pdf mention 2 "$demo\marker.json" | Out-Null
if ($LASTEXITCODE) { throw 'Marker unavailable' }
& $tool citations $pdf reference $mention.Reference "$demo\entry.json" | Out-Null
if ($LASTEXITCODE) { throw 'Entry unavailable' }
foreach ($item in 'marker','entry') {
    $saved = Get-Content -Raw "$demo\$item.json" | ConvertFrom-Json
    if (($saved.Digest -join ',') -ne ($report.Digest -join ',')) { throw 'PDF changed' }
    & $tool reopen $pdf "$demo\$item.json" "$demo\$item.png"
    if ($LASTEXITCODE) { throw 'Reopen failed' }
}
Get-ChildItem "$demo\*.png" | Format-Table Name, Length
```

Inspect the two PNGs. Keep reports, locators and renders private. Each CLI selection scans the current bytes again and requires a new output path. For a real collection choose a file from `Files`, use its one-based `Document` index to find the matches and compare its document digest with the citation report. Choose a mention by physical page, character positions and context. A collection match number need not equal a mention number.

## Interpret the report

Call `doc.Citations(ctx)` in Go or run `doc-a1 citations <pdf>`. The CLI writes JSON to stdout. All CLI selections use one-based decimal positions in filtered source order. An entry's printed number is separate from its position.

- Every detected marker has its own `Source` locator. `ContextBefore` and `ContextAfter` contain up to 16 filtered characters each. For a `suggested` mention, read `report.References[m.Reference-1].Source`. For `ambiguous` or `unresolved`, `Reference` is zero. Check `Reason`. Both source types support `documents.Reopen(path, loc)`.
- Exit 0 means a complete scan, even with no links. `Complete` describes processing of the available text layer. Blank or textless pages appear in `NoTextPages` and withhold links. On `ErrPartial` or `ErrAllPagesFailed`, inspect `Failures` and `Issues` in the exit-1 report. No links or locator files are produced from incomplete scans. Other errors, including cancellation, invalid selections and output failures, also exit 1.
- Expect single bracketed numbers in prose before a standalone English **References** or **Bibliography** heading. The numbered opening lines must follow one style (`[1]` or `1.`) in sequence from one with at least two bibliography-like lines. Multiple sections, duplicates, suspect visibility and unsupported context can prevent linking. A stray incomplete label blocks its own number. Groups and ranges are never expanded. Number zero denotes an unsupported marker.
- This is a heuristic. Equations, lists, clipped or overlapping text and merged columns can mislead it. A blank digit box at 800 pixels blocks a link. Ink alone cannot identify the printed glyph. The locator preserves the selected filtered span, including only the trimmed opening line of a wrapped entry. It cannot establish publication identity or validate the cited claim. No OCR, external lookup, author–year or superscript resolution is performed.

Limits per run include 500 pages, 200,000 filtered characters per page, 5,000 combined mentions and entries, 500,000 selected characters including headings, 10,000 characters per span and 10,000 omission issues. Existing PDFium and highlight limits apply.

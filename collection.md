# Search a local collection on Windows

Use the [Windows setup](cmd/doc-a1/README.md) and the same native PDFium DLL as single-file search. Select files, folders or both. No index or network service is required.

## Find and reopen a repeated passage

Run this example from the module root in PowerShell. It creates a synthetic PDF and a second copy in a new temporary folder. Set `SCHOLAR_PDFIUM_DLL` to the absolute path of the trusted DLL first.

```powershell
$demo = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path "$demo\papers" | Out-Null
$env:DOC_TEST_PDF = "$demo\papers\study.pdf"
go test -run TestVisibleSecondOccurrenceReopens -count=1 .
Remove-Item Env:DOC_TEST_PDF
Copy-Item "$demo\papers\study.pdf" "$demo\copy.pdf"
go build -o "$demo\doc-a1.exe" ./cmd/doc-a1
& "$demo\doc-a1.exe" collection -save "$demo\hit.json" -file 2 -match 2 "stable result" "$demo\papers" "$demo\copy.pdf"
& "$demo\doc-a1.exe" reopen "$demo\copy.pdf" "$demo\hit.json" "$demo\page.png"
```

The report has two file references and one document. The second match is on physical page 3. Inspect the highlighted page. Reopening through either unchanged copy checks the original bytes, page, character indices, context and geometry. Replacing a file invalidates its old locator.

Omit `-save` for a report only. Add `-recursive` to descend into folders. Put `--` before a literal that begins with a dash. Search is case-sensitive, with no whitespace or Unicode normalization. A valid search writes JSON to stdout, including on incomplete coverage. Diagnostics go to stderr. Check the exit code and `Complete`. Exit 1 can also mean an invalid request or output failure. Saving requires a complete search, a valid selection and a new destination. Positions are decimal even with leading zeros. Both selection flags default to 1 and refer to this run's file and match positions. Keep reports, paths, contexts and images private.

## Read the result

```go
opts := documents.CollectionOptions{Recursive: true}
report, err := documents.SearchCollection(ctx, "42.75 mg", paths, opts)
if err != nil && !errors.Is(err, documents.ErrPartial) {
    return err
}
for _, f := range report.Files {
    fmt.Println(f.Path, f.Status, f.Reason)
    if f.Document == 0 {
        continue
    }
    doc := report.Documents[f.Document-1]
    fmt.Println(doc.NoTextPages, doc.Failures, doc.Issues)
    for _, hit := range doc.Matches {
        fmt.Println(hit.Page, hit.Visibility)
        // Keep f.Path with hit. Use documents.Reopen(f.Path, hit) to verify it.
    }
}
```

- Inputs are visited in argument order. Folder names are sorted lexically and visited depth first. Only folder entries ending in `.pdf` (any case) are selected. Explicit files are tried regardless of extension. Select local paths without junctions or symbolic links. Discovery and source checks skip or reject paths containing reparse points, including their descendants. UNC paths are unsupported.
- Each reference records its one-based `Input` and absolute `Path`. Repeated paths and copies are retained. Failure to verify one path leaves unchanged copies eligible for search. `Document` is the one-based position of the shared SHA-256 group, or zero when unavailable. Groups follow the first surviving reference. Count matches once per group. Within each group the order is physical page, descending bottom coordinate, then ascending left coordinate. Run IDs change between searches.
- `complete` covers the filtered text layer. Check `NoTextPages` even on success. A scan can have no searchable text. A complete empty folder or a skipped non-PDF or excluded subfolder is accounted for without failing the run. A skipped reparse point makes the run incomplete. An oversized or unreadable folder gets a failure at that folder instead of an arbitrary subset.
- `partial` preserves usable matches. `failed` means no usable search for that reference. Check physical page failures and possible omissions in `Issues`. Either status makes the collection return `ErrPartial`, even if every file failed. Never infer absence from an incomplete search.
- On cancellation or collection timeout, matches are discarded. The in-memory report's `RetryPaths()` returns the original selections. Otherwise it returns the failed, partial and unresolved skipped paths, including each affected alias. Correct the cause, then pass a nonempty retry list to a new search with the same query and options. Retry results cover only that selection. Rerun all inputs for a current combined view. A retry reads current bytes and never trusts prior results.

## Work limits

One document runs at a time. Limits are 4,096 combined selections and directory entries, 32 levels of directory descent, 256 MiB per file, 4 GiB of admitted file sizes including aliases, 1,024 pages per document and 4,096 pages per run. The run allows 8,192 matches, 1,048,576 matched character positions and 8,192 unresolved ranges. Exhaustion can affect later files. Split the selection or use a more specific query. The [single-file limits](cmd/doc-a1/README.md) still apply.

A ten-minute run deadline and 90-second file search deadline are cooperative. A filesystem read or native call in progress can take longer. The optional `Progress` channel receives best-effort file and page starts. A zero page indicates a file check. Keep the channel open until return and use the final report for accounting. The library rechecks each referenced path before returning. This is a sequence of checks, with no simultaneous filesystem snapshot. Always verify the locator again before using evidence.

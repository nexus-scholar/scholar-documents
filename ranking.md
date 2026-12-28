# Rank passages in a local collection

Use keyword ranking when the words you remember may be separated or reordered. Use [literal collection search](collection.md) for quotations, exact units, case, signs and identifiers. Both run locally. Ranking builds no persistent index and uses no model.

## Find a passage and check its source

Follow the [Windows setup](cmd/doc-a1/README.md), set `SCHOLAR_PDFIUM_DLL` and run in PowerShell from the module root. The test creates two original synthetic papers. The top passage reports **no yield reduction**. Read the sentence on the page before interpreting a score.

```powershell
$demo = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
$papers = "$demo\papers"
New-Item -ItemType Directory -Path $papers | Out-Null
$env:DOC_RANK_DIR = $papers
try {
    go test -count=1 -run '^TestRankWalkthrough$' .
    if ($LASTEXITCODE) { throw 'Fixture failed' }
} finally { Remove-Item Env:DOC_RANK_DIR }
$tool = "$demo\doc-a1.exe"
go build -o $tool ./cmd/doc-a1
if ($LASTEXITCODE) { throw 'Build failed' }
$query = "tomato drought yield"
$report = & $tool rank -save "$demo\hit.json" -rank 1 -span 2 $query $papers | ConvertFrom-Json
if ($LASTEXITCODE -or !$report.Complete) { throw 'Check the file and page outcomes' }
$report.Results | Format-Table Document, Page, Score, MatchedTerms, Text -Wrap
$hit = $report.Results[0]
$hit.Spans | Format-Table Page, ContextBefore, Text, ContextAfter
$file = $report.Files | Where-Object Document -eq $hit.Document | Select-Object -First 1
& $tool reopen $file.Path "$demo\hit.json" "$demo\yield.png"
if ($LASTEXITCODE) { throw 'Check the source and saved locator' }
Get-Item "$demo\yield.png"
```

Inspect the highlight of **yield** on page 1. For your own files, first run `doc-a1 rank "keywords" <path> ...` without saving. Choose a result and occurrence, then repeat with `-save`, `-rank` and `-span`. Each command searches the current selection again. Check its new report because rankings can change. Positions are one-based decimal and default to 1. Use a new output name. Add `-recursive` to include subfolders or `--` before a query beginning with a dash.

## Read the results

In Go, call `documents.RankCollection(ctx, query, paths, documents.CollectionOptions{})`. The report embeds [collection file mapping, coverage and retry behavior](collection.md). Each result's `Document` identifies a verified byte group. Select an associated path from `Files`. Reopen a chosen `hit.Spans[i]` with `documents.Reopen(path, loc)`. `Documents[].Matches` is unused in ranked mode.

- Any query term can match. `MatchedTerms` lists distinct matches in query order. `Spans` preserves every matched occurrence in filtered source order, with its own original text, character indices and locator. Disjoint terms are separate highlights. `Text` shows contiguous filtered context from the first token through the last. It can cut sentences, omit surrounding punctuation or mix columns. Check the original page.
- On `ErrPartial`, surviving passages are ranked. Inspect file statuses, `Failures`, `Issues` and `NoTextPages`. The CLI writes the report to stdout, exits 1 and withholds locator export. Cancellation discards all scores. Retry the whole selection for a combined ranking. Scores depend on which documents survive. Exit 0 with no hits is possible. Keep reports, paths and locators private.

## How scores are calculated

`unicode-keywords-v1` uses Unicode lowercase, runs of letters and numbers with combining marks, decimal points between digits, signs directly before digits and signed exponents. It does no stemming, stop-word removal or Unicode normalization. Case folding can conflate units. Hyphens, punctuation and broken PDF text can change matches. The preview does not infer synonyms or meaning.

`page-80-tokens-2000-runes-v1` uses consecutive nonoverlapping windows of at most 80 tokens and 2,000 Unicode code points on one physical page. A filtered omission ends a passage. Empty windows never count. Each surviving byte group contributes once. Failed pages contribute nothing. A processed page with an unresolved omission can contribute independent passages on either side.

For each distinct matched query term, add the following BM25 contribution, with natural logarithm, `k1 = 1.2` and `b = 0.75`.

```text
ln(1 + (N - df + 0.5) / (df + 0.5)) × tf × (k1 + 1) / (tf + k1 × (1 - b + b × length / meanLength))
```

`N` counts all eligible passages, including those without hits. `df` counts passages containing the term, `tf` counts its occurrences and length is in tokens. Ties retain first surviving file order, physical page and filtered position. An empty corpus yields zero mean length and no results. Scores are neither probabilities nor measures of scientific support.

The [collection limits](collection.md#work-limits) apply. Each matched occurrence consumes one match and its character positions. Additional limits are 32 distinct query terms, 2,000 code points per token and 4,194,304 processed tokens per run. Budget exhaustion can affect later files. Narrow the selection or use more specific keywords.

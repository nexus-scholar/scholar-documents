# Review scientific tables on the source page

Use `Document.SuggestTables(ctx, page)` to look for a table body on one unrotated physical page. Page numbers start at one. This experimental Go API is opt-in. For a complete rectangular grid, [SuggestRuledTable](ruled-tables.md) remains available separately.

```go
result, err := doc.SuggestTables(ctx, page)
if err != nil {
    return err
}
for _, table := range result.Tables {
    if len(table.Cells) == 0 {
        fmt.Println(table.Reason)
        // Render table.Source to review the region manually.
        continue
    }
    for _, cell := range table.Cells {
        if cell.ColumnHeader == 0 {
            continue
        }
        row := table.Cells[cell.RowHeader-1]
        column := table.Cells[cell.ColumnHeader-1]
        fmt.Println(row.Text, column.Text, cell.Text)
        // Inspect all three Source locators before using the measurement.
    }
}
```

Check errors first. `ErrPartial` with `Issues` means unresolved omissions prevented table review. Cancellation or a changed source invalidates all suggestions. With a nil error, an empty `Tables` slice means the detector abstained. Check `Reason`. The page may still contain tables.

## What to verify

Pass a table or cell's `Source` to `doc.RenderRegionAtWidth(source, 1600)`. The visual locator records document and engine fingerprints, page, crop, rotation and PDF coordinates. A cell highlights the character bounds. Its row and column numbers start at one. Header references are one-based positions in the same table's `Cells` slice, zero on headers. Keep cells in their original order. A locator verifies where to look. It cannot authenticate a transcription or a header relationship.

Compare signs, decimal separators, exponents, units and header levels against the page. Text is a tentative literal. The API performs no unit conversions and assigns no footnotes. Save the source region if you need to check an interpretation later.

## Detection limits

- `rule-pair` uses horizontal vector segments and aligned text. `whitespace` looks for at least three aligned numeric rows separated by gaps. Multiple non-overlapping bodies may be suggested. Either method can mistake prose or figures for tables, split a body or include extra text.
- Only a simple single heading row, text row labels and aligned numeric fields qualify for transcription. Each field needs contiguous text in one object. The detector checks ink and compares row interiors with text-only renders at 800 and 1600 pixels. It tolerates thin vertical rules in empty gutters. Unsupported structure or paint leaves the region available without cells.
- Overlapping glyphs, unusual fonts, encodings and marks outside the checked bands can still mislead the detector. Inspect the original even when every cell has text. Complex headers, split values, superscript exponents and missing cells may prevent transcription.
- Work limits, nested graphics, rotated pages and missing text layers can prevent detection. There is no OCR or cross-page joining.

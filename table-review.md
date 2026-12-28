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
    units := make(map[int]bool)
    for _, cell := range table.Cells {
        if cell.UnitCell != 0 {
            units[cell.UnitCell] = true
        }
    }
    for i, cell := range table.Cells {
        if cell.ColumnHeader == 0 || units[i+1] {
            continue
        }
        row := table.Cells[cell.RowHeader-1]
        column := table.Cells[cell.ColumnHeader-1]
        unit := ""
        if cell.UnitCell != 0 {
            unit = table.Cells[cell.UnitCell-1].Text
        }
        fmt.Println(row.Text, column.Text, cell.Text, unit)
        // Check the measurement, both headers and any linked unit on the page.
    }
}
```

Check errors first. `ErrPartial` with `Issues` means unresolved omissions prevented table review. Cancellation or a changed source invalidates all suggestions. With a nil error, an empty `Tables` slice means the detector abstained. Check `Reason`. The page may still contain tables.

## What to verify

Pass a table or cell's `Source` to `doc.RenderRegionAtWidth(source, 1600)`. The visual locator records document and engine fingerprints, page, crop, rotation and PDF coordinates. A cell highlights the character bounds. Text clipped to those bounds may include part of a neighboring label. Inspect the surrounding page as well. Its row and column numbers start at one. Header references are one-based positions in the same table's `Cells` slice, zero on headers. Keep cells in their original order. A locator verifies where to look. It cannot authenticate a transcription or a header relationship.

Compare signs, decimal separators, exponents, units and header levels against the page. Text is a tentative literal. For an explicit label, Value and Unit layout, a nonzero `UnitCell` is the one-based position of the separate unit in the same row. Check that cell as well. A zero link leaves the unit unspecified or in the original literal or heading. A conflicting parenthesized row unit can prevent all cell links for a table. The API performs no conversions and assigns no footnotes. Save the source region if you need to check an interpretation later.

## Detection limits

- `rule-pair` uses horizontal vector segments and aligned text. `whitespace` looks for locally aligned numeric rows separated by gaps. Three complete data rows normally provide support. With three or more columns, two complete rows and a separator visibly spanning the heading at both render widths can suffice. Multiple non-overlapping bodies may be suggested. Either method can mistake prose or figures for tables, split a body or include extra text.
- Only a simple single heading row, text row labels and aligned numeric fields qualify for transcription. Each value needs contiguous text in one object. Header words may occupy separate objects when the original text layer supplies the intervening space. Four-digit increasing column labels require a visible separating line. Duplicate headings, inconsistent units or ambiguous placement can prevent transcription. The detector checks ink and compares row interiors with text-only renders at 800 and 1600 pixels. It tolerates thin vertical rules in empty gutters. Unsupported structure or paint leaves the region available without cells.
- A headed matrix can include repeated assignments such as `dose=-1.2 mg` alongside an independent numeric column. Compact scientific notation, decimal commas and simple uncertainty expressions stay literal. An index or a run of consecutive integers alone cannot corroborate an assignment. An assignment does not override the printed header. A broad note can remain in the review region without becoming a header. Check its meaning on the page.
- Overlapping glyphs, unusual fonts, encodings and marks outside the checked bands can still mislead the detector. Inspect the original even when every cell has text. Complex headers, split values, raised exponents, unknown units and missing cells may prevent transcription.
- Work limits, nested graphics, rotated pages and missing text layers can prevent detection. There is no OCR or cross-page joining.

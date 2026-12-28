# Ruled table suggestions

Call `Document.SuggestRuledTable(ctx, page)` with a physical page number starting at 1. This experimental API looks for one rectangular grid on an unrotated page. It looks for continuous rules with matching endpoints so a separate page header or margin line can be ignored. Two detected grids cause abstention. A suggestion can still be wrong.

- Check the error first. `ErrPartial` with `Issues` means text coverage has unresolved omissions. No cells are offered. Cancellation and source changes invalidate the result.
- With a nil error and no `Cells`, read `Reason`. The detector abstained. A table may still be present.
- Each candidate cell has a one-based row and column, tentative `Text` and a source-bound `Source`. Pass the locator to `RenderRegionAtWidth` to inspect the original value, sign, decimal point, units and associated headers. Equal values in different cells have distinct regions.

The detector looks for at least two rows and two columns. At 800 pixels wide it considers horizontal runs of at least 80 pixels and vertical runs of at least 24 pixels. Each candidate must have simple text and white cell interiors. The detector compares the original page with a render of the cell text alone at widths of 800 and 1600 pixels. It checks for ink inside each projected non-space character box and rejects differences inside those boxes or the cell interiors. A narrow band around each rule is excluded from the interior check. Shading, additional marks, crossing text, multiple text objects in a cell and unsupported clipping can cause abstention.

These checks cannot verify character encoding, distinguish all overlapping glyphs or detect every missing, faint or short rule. `PageText`, when present, is filtered page extraction and can contain obscured text. It is withheld on a failed cell paint check. Use `PageSource` when available to review surrounding notes. The API does not infer headers, units or footnote relationships. OCR, merged cells, multiline cells and unruled tables are unsupported.

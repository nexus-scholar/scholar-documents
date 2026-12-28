# Mark a figure or table on the rendered page

Use the [Windows setup](cmd/doc-a1/README.md) and open the PDF with `documents.Open`. Call `Close` when finished. This workflow also works on scanned pages. It uses the original page image without extracting text.

## Select a region

```go
img, frame, err := doc.RenderPageAtWidth(page, 1001)
if err != nil {
    return err
}
// Display img. The selection must use the actual img.Bounds().
pixels := selectOnImage(img) // caller returns an image.Rectangle
mark, err := doc.MarkPixels(frame, pixels)
if err != nil {
    return err
}
```

- Physical pages start at 1. Width is 1–2,400 pixels. If rounded height exceeds 10,000 pixels, request a smaller width.
- Keep the original `*PageFrame` in Go. Only the latest successful `RenderPageAtWidth` on that open document is current. Bind each selection to the frame actually shown. Discard stale events after a page or zoom change. Do not serialize the frame.
- Coordinates are integer pixel edges, measured from the top left. Convert each displayed point relative to the **image content** using the actual raster width and height. Reject out-of-bounds points and zero-area drags. Normalize the two corners, round minima down and maxima up once. The maximum edges are exclusive and can equal the image width and height. PDFium handles the crop and page rotation.
- Keep the complete `VisualLocator` as JSON when saving. It records PDF page units, source and engine digests, physical page, effective bounds and rotation. Retain the original numbers without rounding. The package creates no library item and writes no file.

## Return after restart

Decode the saved JSON into a `documents.VisualLocator` and open the authorized PDF again. A moved copy with identical bytes can be used.

```go
img, frame, err := reopened.RenderPageAtWidth(mark.Page, 1511)
if err != nil {
    return err
}
overlay, err := reopened.Project(frame, mark)
if err != nil {
    return err
}
showOverlay(img, overlay) // caller displays the image and rectangle
```

For a highlight drawn by the library, use `reopened.RenderRegionAtWidth(mark, 1511)`. If a mark collapses at low resolution, retry at a larger permitted width. On a source or geometry mismatch, keep the old evidence and ask for the original file. Do not silently move the mark. Source checks cannot authenticate an edited locator or establish what the figure means.

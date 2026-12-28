//go:build windows

package documents

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
)

func validateProvenance(loc Locator) error {
	p := loc.Provenance
	if p.RequestedFirst == 0 && p.RequestedLast == 0 && p.DocumentPages == 0 && p.RunID == "" && p.Coverage == "" && p.Engine == "" && p.EngineVersion == "" && p.Model == "" && p.ModelVersion == "" && p.EngineDigest == ([32]byte{}) && p.Profile == "" && p.FilterRevision == "" && p.TextLayer == "" && p.TextTransform == "" && p.GeometryTransform == "" && p.Visibility == "" && p.Authenticity == "" && len(p.Warnings) == 0 {
		return nil
	}
	id, err := hex.DecodeString(p.RunID)
	if err != nil || len(id) != 16 {
		return errors.New("invalid locator provenance")
	}
	if p.RequestedFirst < 1 || p.RequestedFirst > loc.Page || p.RequestedLast < loc.Page || p.RequestedLast > p.DocumentPages {
		return errors.New("invalid extraction page range")
	}
	if p.Coverage == "complete" && slices.Contains(p.Warnings, incompleteWarning) {
		return errors.New("inconsistent locator coverage")
	}
	if (p.Coverage != "complete" && p.Coverage != "partial") || p.Engine != "PDFium" || p.EngineVersion != knownEngineVersion(loc.EngineDigest) || p.Model != "none" || p.ModelVersion != "" || p.EngineDigest != loc.EngineDigest || p.Profile != extractionProfile || p.FilterRevision != loc.FilterRevision || p.TextLayer != "filtered" || p.TextTransform != "exact Unicode; no normalization" || p.GeometryTransform != "PDFium page units; bottom-left origin; effective bounds and rotation recorded" || p.Visibility != loc.Visibility || p.Authenticity != "unverified" || len(p.Warnings) == 0 || p.Warnings[0] != visibilityWarning {
		return errors.New("inconsistent locator provenance")
	}
	return nil
}

// validateLocator rechecks recorded page character indices without searching
// for the passage. It verifies correspondence, not selection provenance.
func (d *Document) validateLocator(loc Locator) error {
	if loc.Text == "" || loc.Page < 1 || len(loc.CharacterIndices) == 0 || len(loc.CharacterIndices) != len([]rune(loc.Text)) || len(loc.CharacterIndices) > 10000 {
		return errors.New("invalid saved locator")
	}
	if err := validateProvenance(loc); err != nil {
		return err
	}
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(loc.Page)
	if err != nil {
		return err
	}
	defer native.closePage(p)
	if loc.Provenance.RunID != "" && loc.Provenance.DocumentPages != int(native.pageCount(d.handle)) {
		return errors.New("document page count mismatch")
	}
	crop, rotation, err := pageMetadata(p)
	if err != nil {
		return err
	}
	if crop != loc.CropBox || rotation != loc.Rotation {
		return errors.New("locator page geometry changed")
	}
	data, err := inspectPage(context.Background(), p, crop)
	if err != nil {
		return err
	}
	first := loc.CharacterIndices[0]
	span := sort.Search(len(data.unresolved), func(i int) bool { return data.unresolved[i].end > first })
	if span < len(data.unresolved) && data.unresolved[span].start <= loc.CharacterIndices[len(loc.CharacterIndices)-1] {
		return errors.New("saved character range intersects unresolved clip omission")
	}
	pos := sort.SearchInts(data.indexes, first)
	if pos >= len(data.indexes) || len(loc.CharacterIndices) > len(data.indexes)-pos {
		return errors.New("saved character range unavailable")
	}
	for i, index := range loc.CharacterIndices {
		if data.indexes[pos+i] != index {
			return errors.New("saved character range changed")
		}
	}
	end := pos + len(loc.CharacterIndices)
	if strings.ContainsRune(loc.Text, hiddenBoundary) || string(data.text[pos:end]) != loc.Text {
		return errors.New("saved text changed or includes omitted content")
	}
	before, after := data.selectionContext(pos, end)
	// A legacy v6 locator can still describe an independent passage. Never
	// silently shorten its saved context to fit beside a newly reported issue.
	clippedBefore := len([]rune(before)) < min(16, pos)
	clippedAfter := len([]rune(after)) < min(16, len(data.text)-end)
	if (clippedBefore && len([]rune(loc.ContextBefore)) > len([]rune(before))) || (clippedAfter && len([]rune(loc.ContextAfter)) > len([]rune(after))) {
		return errors.New("saved context intersects unresolved clip omission")
	}
	if (clippedBefore || clippedAfter) && loc.Provenance.Coverage != "partial" {
		return errors.New("context bounded by unresolved clip omission requires partial coverage")
	}
	if before != loc.ContextBefore || after != loc.ContextAfter {
		return errors.New("saved text or context changed")
	}
	r, visibility, err := selectionGeometry(data, loc.CharacterIndices)
	if err != nil {
		return err
	}
	if r != loc.Region || visibility != loc.Visibility {
		return errors.New("saved geometry or visibility changed")
	}
	return d.checkSource()
}

// Reopen checks the saved source span and verifies it can render at the
// default width. It never searches for a substitute. For an image from an
// already open document, call RenderHighlight directly.
func Reopen(path string, loc Locator) (Locator, error) {
	// Check the digest of the actual bounded snapshot before loading PDFium.
	// RenderHighlight verifies the page metadata, range and current file again.
	d, err := openContext(context.Background(), path, &loc.Digest)
	if err != nil {
		return Locator{}, err
	}
	defer d.Close()
	if _, err = d.RenderHighlight(loc); err != nil {
		return Locator{}, err
	}
	return loc, nil
}

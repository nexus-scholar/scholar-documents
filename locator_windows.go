//go:build windows

package documents

import (
	"context"
	"encoding/hex"
	"errors"
	"sort"
)

// Older locators are rechecked using the current filter, not the old one.
func supportedFilterRevision(revision string) bool {
	return revision == filterRevision || revision == previousFilterRevision
}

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
	data, err := inspectPageWithPreviousContext(context.Background(), p, crop, loc.FilterRevision == previousFilterRevision)
	if err != nil {
		return err
	}
	first := loc.CharacterIndices[0]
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
	if string(data.text[pos:end]) != loc.Text {
		return errors.New("saved text or context changed")
	}
	contextText, contextIndexes, contextPos := data.text, data.indexes, pos
	if loc.FilterRevision == previousFilterRevision {
		contextText, contextIndexes = data.previousText, data.previousIndexes
		contextPos = sort.SearchInts(contextIndexes, first)
		if contextPos >= len(contextIndexes) || len(loc.CharacterIndices) > len(contextIndexes)-contextPos {
			return errors.New("saved previous context unavailable")
		}
		for i, index := range loc.CharacterIndices {
			if contextIndexes[contextPos+i] != index {
				return errors.New("saved previous character range changed")
			}
		}
	}
	contextEnd := contextPos + len(loc.CharacterIndices)
	if string(contextText[contextPos:contextEnd]) != loc.Text || string(contextText[max(0, contextPos-16):contextPos]) != loc.ContextBefore || string(contextText[contextEnd:min(len(contextText), contextEnd+16)]) != loc.ContextAfter {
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
func Reopen(path string, loc Locator) (Locator, error) {
	digest, e := hashSource(path)
	if e != nil {
		return Locator{}, e
	}
	if digest != loc.Digest {
		return Locator{}, errors.New("source changed")
	}
	d, e := Open(path)
	if e != nil {
		return Locator{}, e
	}
	defer d.Close()
	if d.digest != loc.Digest {
		return Locator{}, errors.New("source changed")
	}
	if loc.EngineDigest != engineDigest || !supportedFilterRevision(loc.FilterRevision) {
		return Locator{}, errors.New("locator engine or filter changed")
	}
	lock.Lock()
	p, metaErr := d.page(loc.Page)
	if metaErr == nil {
		var crop Region
		var rotation int
		crop, rotation, metaErr = pageMetadata(p)
		native.closePage(p)
		if metaErr == nil && (crop != loc.CropBox || rotation != loc.Rotation) {
			metaErr = errors.New("locator page geometry changed")
		}
	}
	lock.Unlock()
	if metaErr != nil {
		return Locator{}, metaErr
	}
	if loc.Page < 1 || loc.Page > d.PageCount() || loc.Text == "" || loc.Region.Right <= loc.Region.Left || loc.Region.Top <= loc.Region.Bottom {
		return Locator{}, errors.New("invalid saved locator")
	}
	if e = d.validateLocator(loc); e != nil {
		return Locator{}, e
	}
	if _, e = d.render(loc.Page, &loc.Region, 800); e != nil {
		return Locator{}, e
	}
	return loc, nil
}

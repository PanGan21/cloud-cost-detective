package ai

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// evidenceIndex gives E-IDs and F-IDs that are unique in a conversation (section 5.8.2).
type evidenceIndex struct {
	nextE, nextF int
	// fids maps each finding key of the conversation to its F-ID.
	fids map[string]string
	// known holds all IDs of the conversation, for answer validation.
	known map[string]bool
	// items are the evidence of this question, in the order of their IDs.
	items []Evidence
	// rows counts the evidence rows that the tools returned, also a row that repeats an item. A tool call with no
	// rows adds no period to "Data used".
	rows int
}

// newEvidenceIndex continues the IDs of the earlier questions of a conversation.
func newEvidenceIndex(earlier [][]Evidence) *evidenceIndex {
	ix := &evidenceIndex{nextE: 1, nextF: 1, fids: map[string]string{}, known: map[string]bool{}}
	for _, turn := range earlier {
		for _, e := range turn {
			ix.known[e.ID] = true
			n, _ := strconv.Atoi(e.ID[1:])
			switch {
			case strings.HasPrefix(e.ID, "E"):
				ix.nextE = max(ix.nextE, n+1)
			case strings.HasPrefix(e.ID, "F"):
				ix.nextF = max(ix.nextF, n+1)
				ix.fids[e.FindingKey] = e.ID
			}
		}
	}
	return ix
}

// add gives a new E-ID to one evidence item. An item with the same label and query as an earlier item
// of the question keeps the ID of that item, so two tools that read the same records do not repeat the evidence.
func (ix *evidenceIndex) add(label, value string, ref *domain.QueryRef) string {
	ix.rows++
	for _, e := range ix.items {
		if e.Label == label && sameQuery(e.QueryRef, ref) {
			return e.ID
		}
	}
	id := "E" + strconv.Itoa(ix.nextE)
	ix.nextE++
	ix.known[id] = true
	ix.items = append(ix.items, Evidence{ID: id, Label: label, Value: value, QueryRef: ref})
	return id
}

func sameQuery(a, b *domain.QueryRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Function == b.Function && bytes.Equal(a.Params, b.Params)
}

// finding returns the F-ID of a finding. A finding keeps its F-ID for the whole conversation.
func (ix *evidenceIndex) finding(key, title string) string {
	id, ok := ix.fids[key]
	if !ok {
		id = "F" + strconv.Itoa(ix.nextF)
		ix.nextF++
		ix.fids[key] = id
		ix.known[id] = true
	}
	for _, e := range ix.items {
		if e.ID == id {
			return id
		}
	}
	ix.items = append(ix.items, Evidence{ID: id, Label: title, FindingKey: key})
	return id
}

// clone returns a copy, so that a tool call that fails can return its IDs.
func (ix *evidenceIndex) clone() evidenceIndex {
	c := *ix
	c.fids, c.known, c.items = maps.Clone(ix.fids), maps.Clone(ix.known), slices.Clone(ix.items)
	return c
}

// restore replaces the index with a copy that clone made.
func (ix *evidenceIndex) restore(c evidenceIndex) { *ix = c }

// findingKey returns the finding of an F-ID of the conversation.
func (ix *evidenceIndex) findingKey(fid string) (string, bool) {
	for key, id := range ix.fids {
		if id == fid {
			return key, true
		}
	}
	return "", false
}

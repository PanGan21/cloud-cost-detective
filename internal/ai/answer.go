package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// Limits of an answer (section 5.8.6).
const (
	maxListItems = 8
	maxTextRunes = 400
)

// rawItem is one item of a list of the model answer. A list item can be a
// string or an object with text, evidence, and test.
type rawItem struct {
	Text     string
	Evidence []string
	Test     string
}

func (r *rawItem) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &r.Text) == nil {
		return nil
	}
	var o struct {
		Text     *string  `json:"text"`
		Evidence []string `json:"evidence"`
		Test     string   `json:"test"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return errors.New("each list item must be a string or an object with the string field text, the list of strings evidence, and the string field test")
	}
	if o.Text == nil {
		return errors.New("a list item has no field text")
	}
	r.Text, r.Evidence, r.Test = *o.Text, o.Evidence, o.Test
	return nil
}

// rawAnswer is the JSON answer of the model before validation.
type rawAnswer struct {
	Facts          *[]rawItem `json:"facts"`
	PossibleCauses *[]rawItem `json:"possible_causes"`
	Unknowns       *[]rawItem `json:"unknowns"`
	NextSteps      *[]rawItem `json:"next_steps"`
}

// parseAnswer reads the answer of the model and checks the schema. The error
// text goes to the model in the one retry, so it says what to change.
func parseAnswer(content string) (rawAnswer, error) {
	text := strings.TrimSpace(stripFence(content))
	if text == "" {
		return rawAnswer{}, errors.New("the answer is empty")
	}
	var a rawAnswer
	dec := json.NewDecoder(strings.NewReader(text))
	if err := dec.Decode(&a); err != nil {
		return rawAnswer{}, fmt.Errorf("the answer is not one JSON object: %v", err)
	}
	if dec.More() {
		return rawAnswer{}, errors.New("the answer has text after the JSON object")
	}
	if !bytes.HasPrefix([]byte(text), []byte("{")) {
		return rawAnswer{}, errors.New("the answer is not a JSON object")
	}
	if a.Facts == nil && a.PossibleCauses == nil && a.Unknowns == nil && a.NextSteps == nil {
		return rawAnswer{}, errors.New("the answer has none of the lists facts, possible_causes, unknowns, and next_steps")
	}
	statements := 0
	for _, list := range []*[]rawItem{a.Facts, a.PossibleCauses, a.Unknowns, a.NextSteps} {
		if list == nil {
			continue
		}
		for _, item := range *list {
			if strings.TrimSpace(item.Text) == "" {
				return rawAnswer{}, errors.New("a list item has an empty text")
			}
		}
		statements += len(*list)
	}
	if statements == 0 {
		return rawAnswer{}, errors.New("all lists are empty: give at least one item in facts, possible_causes, unknowns, or next_steps")
	}
	return a, nil
}

// empty reports whether an answer has no statements, for example after answer validation removed all its facts.
func (a Answer) empty() bool {
	return len(a.Facts)+len(a.PossibleCauses)+len(a.Unknowns)+len(a.NextSteps) == 0
}

func items(list *[]rawItem) []rawItem {
	if list == nil {
		return nil
	}
	return (*list)[:min(len(*list), maxListItems)]
}

// cut shortens a text to the limit of an answer text.
func cut(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxTextRunes {
		return s
	}
	return string([]rune(s)[:maxTextRunes-1]) + "…"
}

// validator checks an answer against the evidence of a conversation (section 5.8.6).
type validator struct {
	ids     map[string]bool
	numbers *numberSet
	// quotes are names of the evidence that the answer can quote exactly. Answer validation skips the plain numbers inside them.
	quotes []string
	red    *redact.Redactor
}

// normalizeID changes "[e1]" into "E1".
func normalizeID(id string) string {
	return strings.ToUpper(strings.Trim(strings.TrimSpace(id), "[]() "))
}

// validate returns the answer with the facts that cite evidence, and the parts of each text.
func (v *validator) validate(a rawAnswer) (Answer, Validation) {
	val := Validation{Errors: []string{}, UnmatchedNumbers: []string{}, UnknownNames: []string{}}
	out := Answer{Facts: []AnswerFact{}, PossibleCauses: []AnswerCause{}, Unknowns: []AnswerText{}, NextSteps: []AnswerText{}}
	for _, item := range items(a.Facts) {
		ids, ok := v.cited(item.Evidence)
		if !ok || len(ids) == 0 {
			val.LeftOut++
			continue
		}
		out.Facts = append(out.Facts, AnswerFact{AnswerText: v.text(item.Text, &val), Evidence: ids})
	}
	for _, item := range items(a.PossibleCauses) {
		ids, _ := v.cited(item.Evidence)
		out.PossibleCauses = append(out.PossibleCauses, AnswerCause{AnswerText: v.text(item.Text, &val), Evidence: ids, Test: v.text(item.Test, &val)})
	}
	for _, item := range items(a.Unknowns) {
		out.Unknowns = append(out.Unknowns, v.text(item.Text, &val))
	}
	for _, item := range items(a.NextSteps) {
		out.NextSteps = append(out.NextSteps, v.text(item.Text, &val))
	}
	return out, val
}

// cited returns the known IDs of a list. ok is false when the list names an ID that does not exist in the conversation.
func (v *validator) cited(list []string) ([]string, bool) {
	out := []string{}
	ok := true
	for _, id := range list {
		id = normalizeID(id)
		if !v.ids[id] {
			ok = false
			continue
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, ok
}

// text splits a text into parts and marks the numbers that match no
// evidence value and the stand-in names that the map does not have.
func (v *validator) text(s string, val *Validation) AnswerText {
	// The CLI prints answers in a terminal, so control and escape characters must not reach it.
	s = cut(clean(s))
	if s == "" {
		return AnswerText{Text: "", Parts: []TextPart{}}
	}
	var marks [][]int
	for _, loc := range redact.Pseudonyms(s) {
		if _, ok := v.red.Real(s[loc[0]:loc[1]]); !ok {
			marks = append(marks, loc)
			val.UnknownNames = append(val.UnknownNames, s[loc[0]:loc[1]])
		}
	}
	var quoted [][]int
	for _, q := range v.quotes {
		quoted = append(quoted, quotes(s, q)...)
	}
	for _, n := range findNumbers(maskCommon(s)) {
		// A plain number inside a quoted name is part of the name, for example "Service 2.0".
		// Answer validation still checks an amount or a percentage inside a name, so that a name cannot add a value.
		if n.kind == plainNumber && inside(quoted, n.start, n.end) {
			continue
		}
		if !v.numbers.matches(n) {
			marks = append(marks, []int{n.start, n.unitEnd})
			val.UnmatchedNumbers = append(val.UnmatchedNumbers, s[n.start:n.end])
		}
	}
	return AnswerText{Text: s, Parts: split(s, marks)}
}

// quotes returns each place where s has the name q at word boundaries.
func quotes(s, q string) [][]int {
	var locs [][]int
	for i := 0; i+len(q) <= len(s); {
		j := strings.Index(s[i:], q)
		if j < 0 {
			break
		}
		start, end := i+j, i+j+len(q)
		if (start == 0 || !isWordByte(s[start-1])) && (end == len(s) || !isWordByte(s[end])) {
			locs = append(locs, []int{start, end})
		}
		i = start + 1
	}
	return locs
}

func inside(ranges [][]int, start, end int) bool {
	return slices.ContainsFunc(ranges, func(r []int) bool { return r[0] <= start && end <= r[1] })
}

// split returns the parts of s. The marked ranges become parts with NotInEvidence.
func split(s string, marks [][]int) []TextPart {
	sort.Slice(marks, func(i, j int) bool { return marks[i][0] < marks[j][0] })
	parts := []TextPart{}
	last := 0
	for _, m := range marks {
		if m[0] < last {
			continue
		}
		if m[0] > last {
			parts = append(parts, TextPart{Text: s[last:m[0]]})
		}
		parts = append(parts, TextPart{Text: s[m[0]:m[1]], NotInEvidence: true})
		last = m[1]
	}
	if last < len(s) {
		parts = append(parts, TextPart{Text: s[last:]})
	}
	return parts
}

// reverseText changes the known stand-in names of a text back to the real names (section 5.8.3).
func reverseText(t AnswerText, reverse func(string) string) AnswerText {
	out := AnswerText{Parts: make([]TextPart, len(t.Parts))}
	var b strings.Builder
	for i, p := range t.Parts {
		text := p.Text
		if !p.NotInEvidence {
			text = reverse(text)
		}
		out.Parts[i] = TextPart{Text: text, NotInEvidence: p.NotInEvidence}
		b.WriteString(text)
	}
	out.Text = b.String()
	return out
}

// reverseAnswer changes the stand-in names of an answer back to the real names with reverse.
func reverseAnswer(a Answer, reverse func(string) string) Answer {
	out := Answer{
		Facts: make([]AnswerFact, len(a.Facts)), PossibleCauses: make([]AnswerCause, len(a.PossibleCauses)),
		Unknowns: make([]AnswerText, len(a.Unknowns)), NextSteps: make([]AnswerText, len(a.NextSteps)),
	}
	for i, f := range a.Facts {
		out.Facts[i] = AnswerFact{AnswerText: reverseText(f.AnswerText, reverse), Evidence: f.Evidence}
	}
	for i, c := range a.PossibleCauses {
		out.PossibleCauses[i] = AnswerCause{AnswerText: reverseText(c.AnswerText, reverse), Evidence: c.Evidence, Test: reverseText(c.Test, reverse)}
	}
	for i, t := range a.Unknowns {
		out.Unknowns[i] = reverseText(t, reverse)
	}
	for i, t := range a.NextSteps {
		out.NextSteps[i] = reverseText(t, reverse)
	}
	return out
}

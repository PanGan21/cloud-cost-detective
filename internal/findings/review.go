package findings

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// ReviewRequest is one review action of the user (section 5.6, review).
type ReviewRequest struct {
	Action domain.ReviewAction
	// Reason is necessary for dismiss. Other actions take no reason.
	Reason domain.DismissReason
	// Note is the reason in the words of the user, for the reason other.
	Note string
	// Suppress makes a suppression. Only for the reason expected.
	Suppress domain.SuppressionDuration
}

// MaxNoteLength is the longest note of a review action, in characters.
const MaxNoteLength = 500

func invalid(fix, format string, args ...any) error {
	return domain.Errorf(domain.KindInvalid, fix, format, args...)
}

func (r ReviewRequest) validate() error {
	if !r.Action.Valid() {
		return invalid("Use acknowledge, dismiss, or resolve.", "%q is not a review action.", r.Action)
	}
	if r.Action != domain.ActionDismiss {
		if r.Reason != "" || r.Note != "" || r.Suppress != "" {
			return invalid("Send a reason, a note, or a suppression only with dismiss.", "The action %s takes no reason.", r.Action)
		}
		return nil
	}
	if !r.Reason.Valid() {
		return invalid("Use expected, not_relevant, false_positive, or other.", "A dismissal needs a reason.")
	}
	if r.Reason == domain.DismissOther && strings.TrimSpace(r.Note) == "" {
		return invalid("Add a note that says why.", "The reason other needs a note.")
	}
	if r.Reason != domain.DismissOther && r.Note != "" {
		return invalid("Remove the note, or use the reason other.", "Only the reason other takes a note.")
	}
	if utf8.RuneCountInString(r.Note) > MaxNoteLength {
		return invalid("Shorten the note.", "The note has more than %d characters.", MaxNoteLength)
	}
	if r.Suppress == "" {
		return nil
	}
	if !r.Suppress.Valid() {
		return invalid("Use 30_days, 90_days, or no_expiry.", "%q is not a suppression duration.", r.Suppress)
	}
	if r.Reason != domain.DismissExpected {
		return invalid("Remove the suppression, or use the reason expected.", "Only the reason expected can make a suppression.")
	}
	return nil
}

var targets = map[domain.ReviewAction]domain.ReviewStatus{
	domain.ActionAcknowledge: domain.ReviewAcknowledged,
	domain.ActionDismiss:     domain.ReviewDismissed,
	domain.ActionResolve:     domain.ReviewResolved,
}

// Review applies a review action to a finding and returns the new review event.
func (s *Service) Review(ctx context.Context, key string, req ReviewRequest) (storage.ReviewEvent, error) {
	if err := req.validate(); err != nil {
		return storage.ReviewEvent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.finding(ctx, key)
	if err != nil {
		return storage.ReviewEvent{}, err
	}
	target := targets[req.Action]
	if f.Status == target {
		return storage.ReviewEvent{}, domain.Errorf(domain.KindConflict, "Choose a different action, or undo the earlier one.",
			"This finding is already %s.", f.Status)
	}
	now := s.now()
	e := storage.ReviewEvent{
		ID: storage.NewID(), FindingKey: key, At: now, Action: req.Action, Reason: req.Reason,
		Note: strings.TrimSpace(req.Note), PreviousStatus: f.Status,
	}
	var sup *storage.Suppression
	if req.Suppress != "" {
		sup = &storage.Suppression{
			ID: storage.NewID(), RuleID: f.RuleID, ScopeKey: f.ScopeKey, Scope: f.Scope, Reason: req.Reason,
			CreatedAt: now, SourceFindingKey: key,
		}
		if days, ok := req.Suppress.Days(); ok {
			expires := now.Add(time.Duration(days) * 24 * time.Hour)
			sup.ExpiresAt = &expires
		}
		e.SuppressionID = sup.ID
	}
	// A resolve records the resolve date. Each analysis run then measures the savings (section 5.5).
	var measured *savings.Measurement
	if target == domain.ReviewResolved && f.Savings != nil {
		r, err := s.resolveDate(ctx, now)
		if err != nil {
			return storage.ReviewEvent{}, err
		}
		m := savings.Waiting(r)
		measured = &m
	}
	if err := s.store.SaveReview(ctx, e, target, sup, measured); err != nil {
		return storage.ReviewEvent{}, err
	}
	return e, nil
}

// changedElsewhere is the error of an undo of a review action that another
// window or command undid first.
func changedElsewhere(status domain.ReviewStatus) error {
	return domain.Errorf(domain.KindConflict, "Check the finding again before you change it.",
		"This finding changed in another window. It is now %s.", status)
}

// Undo reverses the latest review action of a finding that is not undone yet.
func (s *Service) Undo(ctx context.Context, key, eventID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.finding(ctx, key)
	if err != nil {
		return err
	}
	events, err := s.store.ReviewEvents(ctx, key)
	if err != nil {
		return err
	}
	var target, latest *storage.ReviewEvent
	for i := range events {
		if events[i].ID == eventID {
			target = &events[i]
		}
		if events[i].UndoneAt == nil {
			latest = &events[i]
		}
	}
	if target == nil {
		return domain.Errorf(domain.KindNotFound, "Open the history of the finding to see its review actions.",
			"The finding has no review action %s.", eventID)
	}
	if target.UndoneAt != nil {
		return changedElsewhere(f.Status)
	}
	if latest.ID != target.ID {
		return domain.Errorf(domain.KindConflict, "Undo the later action first.",
			"A later review action exists. The finding is now %s.", f.Status)
	}
	return s.store.UndoReview(ctx, *target, s.now())
}

// DeleteSuppression deletes a suppression. The findings that it hid return to
// open. The finding whose dismissal made it stays dismissed.
func (s *Service) DeleteSuppression(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.DeleteSuppression(ctx, id, s.now())
}

// RestoreSuppression undoes the delete of a suppression. It hides the findings
// that the delete opened again, if they are open now.
func (s *Service) RestoreSuppression(ctx context.Context, id string) (SuppressionInfo, error) {
	s.mu.Lock()
	err := s.store.RestoreSuppression(ctx, id)
	s.mu.Unlock()
	if err != nil {
		return SuppressionInfo{}, err
	}
	all, err := s.store.Findings(ctx)
	if err != nil {
		return SuppressionInfo{}, err
	}
	infos, err := s.suppressionInfos(ctx, all)
	if err != nil {
		return SuppressionInfo{}, err
	}
	return infos[id], nil
}

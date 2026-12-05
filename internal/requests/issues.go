package requests

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/notify"
)

func jsonRaw(s string) json.RawMessage { return json.RawMessage(s) }

// IssueView is an issue as the API shows it.
type IssueView struct {
	ID         string         `json:"id"`
	ItemID     string         `json:"itemId"`
	ItemTitle  string         `json:"itemTitle"`
	ItemKind   string         `json:"itemKind"`
	ShowTitle  string         `json:"showTitle,omitempty"`
	Kind       string         `json:"kind"`
	Body       string         `json:"body"`
	Status     string         `json:"status"`
	ReportedBy *UserRef       `json:"reportedBy,omitempty"`
	Comments   int            `json:"commentCount"`
	CreatedAt  time.Time      `json:"createdAt"`
	UpdatedAt  time.Time      `json:"updatedAt"`
	ResolvedAt *time.Time     `json:"resolvedAt,omitempty"`
	Thread     []*CommentView `json:"comments,omitempty"`
}

// CommentView is one reply.
type CommentView struct {
	ID        string    `json:"id"`
	User      *UserRef  `json:"user,omitempty"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

func issueView(i *domain.Issue) *IssueView {
	v := &IssueView{ID: i.ID, ItemID: i.ItemID, ItemTitle: i.ItemTitle, ItemKind: string(i.ItemKind), ShowTitle: i.ShowTitle,
		Kind: i.Kind, Body: i.Body, Status: i.Status, Comments: i.Comments, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
		ResolvedAt: i.ResolvedAt}
	if i.ReportedBy != "" {
		v.ReportedBy = &UserRef{i.ReportedBy, i.ReporterName}
	}
	return v
}

func issueName(i *domain.Issue) string {
	if i.ShowTitle != "" {
		return i.ShowTitle + ": " + i.ItemTitle
	}
	return i.ItemTitle
}

func cleanText(s string, maxLen int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxLen {
		return "", fmt.Errorf("%w: write 1 to %d characters", ErrBadInput, maxLen)
	}
	return s, nil
}

func (s *Service) publishIssue(i *domain.Issue) {
	if s.Bus == nil {
		return
	}
	data := map[string]any{"id": i.ID, "status": i.Status}
	if i.ReportedBy != "" {
		s.Bus.Publish(events.Event{Type: "issue", Data: data, UserID: i.ReportedBy})
	}
	s.Bus.Publish(events.Event{Type: "issue", Data: data, AdminOnly: true})
}

// ReportIssue records a problem with a title the user can see.
func (s *Service) ReportIssue(ctx context.Context, u *domain.User, itemID, kind, body string) (*IssueView, error) {
	if !slices.Contains(domain.IssueKinds, kind) {
		return nil, fmt.Errorf("%w: kind must be one of %s", ErrBadInput, strings.Join(domain.IssueKinds, ", "))
	}
	body, err := cleanText(body, 2000)
	if err != nil {
		return nil, err
	}
	// The API checks this too; the service does not rely on its caller.
	if vis, err := s.Store.Items().Visible(ctx, u.ID, itemID); err != nil {
		return nil, err
	} else if !vis {
		return nil, db.ErrNotFound
	}
	i := &domain.Issue{ItemID: itemID, ReportedBy: u.ID, Kind: kind, Body: body}
	if err := s.Store.Issues().Insert(ctx, i); err != nil {
		return nil, err
	}
	got, err := s.Store.Issues().Get(ctx, i.ID)
	if err != nil {
		return nil, err
	}
	if s.Notify != nil {
		s.Notify.ToAdminsKind(ctx, notify.KindAdminIssue, "Problem reported: "+issueName(got), fmt.Sprintf("%s (%s): %s", u.DisplayName, kind, excerpt(body)),
			"/issues/"+got.ID)
	}
	s.publishIssue(got)
	return issueView(got), nil
}

func excerpt(s string) string {
	if utf8.RuneCountInString(s) <= 140 {
		return s
	}
	r := []rune(s)
	return string(r[:140]) + "…"
}

// Issues lists issues: a user's own, or (admins) everyone's.
func (s *Service) Issues(ctx context.Context, viewer *domain.User, f domain.IssueFilter) ([]*IssueView, error) {
	if !viewer.Role.IsAdmin() {
		f.UserID = viewer.ID
	}
	list, err := s.Store.Issues().List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]*IssueView, len(list))
	for i, x := range list {
		out[i] = issueView(x)
	}
	return out, nil
}

// issueFor loads an issue the viewer may take part in: their own, or any for admins.
func (s *Service) issueFor(ctx context.Context, viewer *domain.User, id string) (*domain.Issue, error) {
	i, err := s.Store.Issues().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !viewer.Role.IsAdmin() && i.ReportedBy != viewer.ID {
		return nil, db.ErrNotFound
	}
	return i, nil
}

// Issue returns one issue with its conversation.
func (s *Service) Issue(ctx context.Context, viewer *domain.User, id string) (*IssueView, error) {
	i, err := s.issueFor(ctx, viewer, id)
	if err != nil {
		return nil, err
	}
	v := issueView(i)
	cs, err := s.Store.Issues().Comments(ctx, id)
	if err != nil {
		return nil, err
	}
	v.Thread = []*CommentView{}
	for _, c := range cs {
		cv := &CommentView{ID: c.ID, Body: c.Body, CreatedAt: c.CreatedAt}
		if c.UserID != "" {
			cv.User = &UserRef{c.UserID, c.UserName}
		}
		v.Thread = append(v.Thread, cv)
	}
	return v, nil
}

// Comment adds a reply; the other side is told.
func (s *Service) Comment(ctx context.Context, u *domain.User, id, body string) (*IssueView, error) {
	i, err := s.issueFor(ctx, u, id)
	if err != nil {
		return nil, err
	}
	body, err = cleanText(body, 2000)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Issues().AddComment(ctx, &domain.IssueComment{IssueID: id, UserID: u.ID, Body: body, CreatedAt: now}); err != nil {
			return err
		}
		return tx.Issues().Touch(ctx, id, now)
	})
	if err != nil {
		return nil, err
	}
	title := "New reply: " + issueName(i)
	if u.ID != i.ReportedBy {
		s.tell(ctx, i.ReportedBy, "issue.comment", title, u.DisplayName+": "+excerpt(body), "/issues/"+id)
	} else if s.Notify != nil {
		s.Notify.ToAdminsKind(ctx, notify.KindAdminIssue, title, u.DisplayName+": "+excerpt(body), "/issues/"+id)
	}
	s.publishIssue(i)
	return s.Issue(ctx, u, id)
}

// SetResolved closes or reopens an issue; the reporter or an admin may.
func (s *Service) SetResolved(ctx context.Context, u *domain.User, id string, resolved bool) (*IssueView, error) {
	i, err := s.issueFor(ctx, u, id)
	if err != nil {
		return nil, err
	}
	status, by, at := domain.IssueOpen, "", (*time.Time)(nil)
	if resolved {
		now := db.Now()
		status, by, at = domain.IssueResolved, u.ID, &now
	}
	if i.Status == status {
		return s.Issue(ctx, u, id)
	}
	if err := s.Store.Issues().SetStatus(ctx, id, status, by, at); err != nil {
		return nil, err
	}
	i.Status = status
	if resolved && u.ID != i.ReportedBy {
		s.tell(ctx, i.ReportedBy, "issue.resolved", "Fixed: "+issueName(i), u.DisplayName+" marked the problem you reported as solved.",
			"/issues/"+id)
	}
	s.publishIssue(i)
	return s.Issue(ctx, u, id)
}

// DeleteIssue removes an issue (admins).
func (s *Service) DeleteIssue(ctx context.Context, id string) error {
	i, err := s.Store.Issues().Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Store.Issues().Delete(ctx, id); err != nil {
		return err
	}
	i.Status = "deleted"
	s.publishIssue(i)
	return nil
}

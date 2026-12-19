package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// Routing 1.7 (elc-temp#70). Hand edits go to the shared draft; PublishDraft applies
// the whole draft in one transaction through the same rules as before (no chains,
// no loops, repoint); a preview is the same run, rolled back.

const (
	defaultHistoryLimit = 100
	maxHistoryLimit     = 500
)

// DraftCreate drafts a new redirect. A path that already redirects is edited, not created.
func DraftCreate(ctx context.Context, repo domain.ReleaseRepository, actor string, input domain.CreateRedirectInput) (*domain.Draft, error) {
	r, err := domain.NewRedirect(input.FromPath, input.ToPath, input.Note, domain.SourceManual)
	if err != nil {
		return nil, err
	}
	d := &domain.Draft{FromPath: r.FromPath(), Action: domain.DraftUpsert, ToPath: r.ToPath(), IsActive: true, Note: r.Note(), DraftedBy: actor}
	return d, repo.WithDraftLock(ctx, func(tx domain.ReleaseRepository) error {
		existing, err := tx.GetByFrom(ctx, r.FromPath())
		if err != nil {
			return err
		}
		if existing != nil {
			return apperr.NewConflictError("đã có chuyển hướng cho đường dẫn " + r.FromPath())
		}
		return tx.PutDraft(ctx, d)
	})
}

// DraftUpdate drafts a change to a published redirect, on top of any change already drafted for it.
func DraftUpdate(ctx context.Context, repo domain.ReleaseRepository, actor string, input domain.UpdateRedirectInput) (*domain.Draft, error) {
	var to string
	if input.ToPath != nil {
		t, err := domain.NormalizeTarget(*input.ToPath)
		if err != nil {
			return nil, apperr.NewValidationError("validation failed", map[string][]string{"to_path": {"đích không hợp lệ"}})
		}
		to = t
	}
	var d *domain.Draft
	err := repo.WithDraftLock(ctx, func(tx domain.ReleaseRepository) error {
		r, err := tx.GetByID(ctx, input.ID)
		if err != nil {
			return err
		}
		if r == nil {
			return apperr.NewNotFoundError("redirect")
		}
		d = &domain.Draft{FromPath: r.FromPath(), Action: domain.DraftUpsert, ToPath: r.ToPath(), IsActive: r.IsActive(), Note: r.Note()}
		pending, err := draftFor(ctx, tx, r.FromPath())
		if err != nil {
			return err
		}
		if pending != nil && pending.Action == domain.DraftUpsert {
			d.ToPath, d.IsActive, d.Note, d.RestoredFrom = pending.ToPath, pending.IsActive, pending.Note, pending.RestoredFrom
		}
		if input.ToPath != nil {
			if to == r.FromPath() {
				return apperr.NewValidationError("validation failed", map[string][]string{"to_path": {"đích trùng với đường dẫn nguồn"}})
			}
			d.ToPath = to
		}
		if input.Note != nil {
			d.Note = strings.TrimSpace(*input.Note)
		}
		if input.IsActive != nil {
			d.IsActive = *input.IsActive
		}
		d.DraftedBy = actor
		return tx.PutDraft(ctx, d)
	})
	return d, err
}

// DraftDelete drafts the removal of a published redirect.
func DraftDelete(ctx context.Context, repo domain.ReleaseRepository, actor, id string) (*domain.Draft, error) {
	var d *domain.Draft
	err := repo.WithDraftLock(ctx, func(tx domain.ReleaseRepository) error {
		r, err := tx.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if r == nil {
			return apperr.NewNotFoundError("redirect")
		}
		d = &domain.Draft{FromPath: r.FromPath(), Action: domain.DraftDelete, DraftedBy: actor}
		return tx.PutDraft(ctx, d)
	})
	return d, err
}

// DiscardDraft drops the draft row for path, or the whole draft when path is "".
func DiscardDraft(ctx context.Context, repo domain.ReleaseRepository, path string) error {
	if path != "" {
		p, err := domain.NormalizePath(path)
		if err != nil {
			return err
		}
		path = p
	}
	return repo.WithDraftLock(ctx, func(tx domain.ReleaseRepository) error { return tx.DiscardDrafts(ctx, path) })
}

func draftFor(ctx context.Context, repo domain.ReleaseRepository, from string) (*domain.Draft, error) {
	drafts, err := repo.ListDrafts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range drafts {
		if drafts[i].FromPath == from {
			return &drafts[i], nil
		}
	}
	return nil, nil
}

// PublishDraft applies the whole draft as one version. With commit false it is a
// preview: the same run, rolled back, returning what would change.
func PublishDraft(ctx context.Context, repo domain.ReleaseRepository, actor, note string, commit bool) (*domain.Release, error) {
	return repo.InRelease(ctx, actor, strings.TrimSpace(note), commit, func(tx domain.ReleaseRepository, v *domain.Version) error {
		drafts, err := tx.ListDrafts(ctx)
		if err != nil {
			return err
		}
		if len(drafts) == 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"draft": {"nháp trống, không có gì để đưa lên"}})
		}
		for _, d := range drafts {
			if d.RestoredFrom != nil {
				v.RestoredFrom = d.RestoredFrom
			}
			if err := applyDraft(ctx, tx, d); err != nil {
				return draftError(d.FromPath, err)
			}
		}
		return tx.DiscardDrafts(ctx, "")
	})
}

func applyDraft(ctx context.Context, tx domain.ReleaseRepository, d domain.Draft) error {
	existing, err := tx.GetByFrom(ctx, d.FromPath)
	if err != nil {
		return err
	}
	if d.Action == domain.DraftDelete {
		if existing == nil {
			return nil
		}
		return tx.Delete(ctx, existing.ID())
	}
	if existing == nil {
		created, err := CreateRedirect(ctx, tx, domain.CreateRedirectInput{FromPath: d.FromPath, ToPath: d.ToPath, Note: d.Note})
		if err != nil || d.IsActive {
			return err
		}
		inactive := false
		_, err = UpdateRedirect(ctx, tx, domain.UpdateRedirectInput{ID: created.ID(), IsActive: &inactive})
		return err
	}
	_, err = UpdateRedirect(ctx, tx, domain.UpdateRedirectInput{ID: existing.ID(), ToPath: &d.ToPath, Note: &d.Note, IsActive: &d.IsActive})
	return err
}

// draftError names the draft row a failure came from.
func draftError(from string, err error) error {
	ae, ok := err.(*apperr.AppError)
	if !ok {
		return err
	}
	msgs := []string{}
	for _, m := range ae.Fields {
		msgs = append(msgs, m...)
	}
	if len(msgs) == 0 {
		msgs = []string{ae.Message}
	}
	msg := from + ": " + strings.Join(msgs, ". ")
	if ae.Code == apperr.NewConflictError("").Code {
		return apperr.NewConflictError(msg)
	}
	return apperr.NewValidationError("validation failed", map[string][]string{"draft": {msg}})
}

// RestorePlan is what a restore put in the draft, and what it warns about.
type RestorePlan struct {
	Drafts   []domain.Draft
	Warnings []string
}

// RestoreVersion writes to the draft what puts back the state of version id, for
// the paths later versions changed. It is published like any draft. Redirects no
// publish touched since (slug changes made after) are left as they are.
func RestoreVersion(ctx context.Context, repo domain.ReleaseRepository, actor string, id int64) (*RestorePlan, error) {
	plan := &RestorePlan{Drafts: []domain.Draft{}, Warnings: []string{}}
	err := repo.WithDraftLock(ctx, func(tx domain.ReleaseRepository) error {
		v, err := tx.GetVersion(ctx, id)
		if err != nil {
			return err
		}
		if v == nil {
			return apperr.NewNotFoundError("phiên bản")
		}
		pending, err := tx.ListDrafts(ctx)
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			return apperr.NewConflictError("nháp đang có thay đổi chưa đưa lên: đưa lên hoặc bỏ nháp trước khi khôi phục")
		}
		items, err := tx.RestorePlan(ctx, id)
		if err != nil {
			return err
		}
		for _, it := range items {
			if it.SlugChanged {
				// the old URL of renamed content must keep its redirect
				plan.Warnings = append(plan.Warnings, it.FromPath+": giữ nguyên, vì đã có redirect tự động do đổi slug sau phiên bản này")
				continue
			}
			d := domain.Draft{FromPath: it.FromPath, Action: domain.DraftDelete, RestoredFrom: &id, DraftedBy: actor}
			if it.State != nil {
				d.Action, d.ToPath, d.IsActive, d.Note = domain.DraftUpsert, it.State.ToPath, it.State.IsActive, it.State.Note
			}
			if err := tx.PutDraft(ctx, &d); err != nil {
				return err
			}
			plan.Drafts = append(plan.Drafts, d)
			if it.ChangedOutside {
				plan.Warnings = append(plan.Warnings, it.FromPath+": đã bị sửa bằng SQL sau phiên bản này, khôi phục sẽ ghi đè")
			}
		}
		if len(plan.Drafts) == 0 && len(plan.Warnings) == 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{
				"version": {fmt.Sprintf("sau phiên bản %d không có thay đổi nào để khôi phục", id)},
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func History(ctx context.Context, repo domain.ReleaseRepository, f domain.HistoryFilter) ([]domain.Change, error) {
	if f.Limit <= 0 {
		f.Limit = defaultHistoryLimit
	}
	if f.Limit > maxHistoryLimit {
		f.Limit = maxHistoryLimit
	}
	if f.FromPath != "" {
		p, err := domain.NormalizePath(f.FromPath)
		if err != nil {
			return nil, err
		}
		f.FromPath = p
	}
	return repo.History(ctx, f)
}

func ListVersions(ctx context.Context, repo domain.ReleaseRepository, limit, offset int) ([]domain.Version, int, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	if offset < 0 {
		offset = 0
	}
	return repo.ListVersions(ctx, limit, offset)
}

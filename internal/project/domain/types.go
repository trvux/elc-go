package domain

import (
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/u-huey/elc-go/internal/platform/apperr"
	"github.com/u-huey/elc-go/internal/platform/media"
	"github.com/u-huey/elc-go/internal/platform/seo"
	"github.com/u-huey/elc-go/internal/platform/titlealign"
)

// ImageAsset re-exports the shared media type — see product/domain/types.go's
// identical alias for why this is centralized rather than duplicated.
type ImageAsset = media.ImageAsset

type Project struct {
	id                string
	title             string
	titleAlign        string
	slug              string
	description       json.RawMessage
	images            []ImageAsset
	isFeatured        bool
	isPublished       bool
	metaTitle         *string
	metaDescription   *string
	orderIndex        int
	projectTypeID     *string
	clientName        string
	location          string
	completedAt       *time.Time
	testimonialQuote  string
	testimonialAuthor string
	facts             ProjectFacts
	createdAt         time.Time
	updatedAt         time.Time
	deletedAt         *time.Time
}

// TitleAlignLeft/Center/Right re-export platform/titlealign — see its doc
// comment (title stays a separate structured field outside the Tiptap
// description, never inside the body itself).
const (
	TitleAlignLeft   = titlealign.Left
	TitleAlignCenter = titlealign.Center
	TitleAlignRight  = titlealign.Right
)

// ProjectTypeRef/CategoryGroupRef/ServiceGroupRef/ServiceRef are lightweight,
// read-only references to entities owned by other modules (project-type,
// group, service). project-type has NOT been migrated to Go yet — this
// module only ever reads project_type via a LEFT JOIN in its own SQL, never
// writes it, same pattern internal/service uses for GroupRef/CategoryRef
// (see internal/service/domain/types.go).
type ProjectTypeRef struct {
	ID   string
	Name string
	Slug string
}

// CategoryGroupRef mirrors exactly what the old TS mapToDomainWithCategory
// read off category.group_categories for a project's category: id+name only
// (no slug) — see modules/project/infrastructure/projectRepo.ts.
type CategoryGroupRef struct {
	ID   string
	Name string
}

// ProjectCategory is one row of the project_category join — a category
// attached to a project under a specific condition (new/used).
type ProjectCategory struct {
	ID        string
	Name      string
	Slug      string
	GroupID   *string
	Condition string
	Group     *CategoryGroupRef
}

// ProjectServiceRef is one row of the project_service join.
type ProjectServiceRef struct {
	ID    string
	Title string
	Slug  string
	Line  string
}

// ProjectWithRelations is what read queries (GetAll/GetByID/GetBySlug)
// return — a Project plus its joined project_type/categories/services.
// Create/Update only ever deal with a plain *Project; the relations
// (categories with condition, service ids) are passed as separate
// parameters — see repository.go's CategoryCondition and Create/Update
// signatures.
type ProjectWithRelations struct {
	*Project
	ProjectType *ProjectTypeRef
	Categories  []ProjectCategory
	Services    []ProjectServiceRef
}

// CategoryCondition is one entry of the project_category join table's
// payload at write time: a category id plus the condition (new/used) it's
// attached under. condition is modeled as a plain string + validation, same
// choice internal/product/domain/types.go made for the identical
// product_condition Postgres enum — not a Go enum type.
type CategoryCondition struct {
	CategoryID string
	Condition  string
}

// AdjacentProject is the prev/next navigation shape used by GetAdjacent.
type AdjacentProject struct {
	Title string
	Slug  string
}

// NewProject validates and creates a new entity from user input.
func NewProject(
	title, slug string,
	titleAlign string,
	description json.RawMessage,
	images []ImageAsset,
	isFeatured, isPublished bool,
	metaTitle, metaDescription *string,
	orderIndex int,
	projectTypeID *string,
	clientName, location string,
	completedAt *time.Time,
	testimonialQuote, testimonialAuthor string,
	facts ProjectFacts,
) (*Project, error) {
	fields := map[string][]string{}

	if errs := validateTitle(title); len(errs) > 0 {
		fields["title"] = errs
	}
	if errs := validateSlug(slug); len(errs) > 0 {
		fields["slug"] = errs
	}
	if errs := seo.ValidateMetaTitle(metaTitle); len(errs) > 0 {
		fields["metaTitle"] = errs
	}
	if errs := seo.ValidateMetaDescription(metaDescription); len(errs) > 0 {
		fields["metaDescription"] = errs
	}
	titleAlign = titlealign.OrDefault(titleAlign, titlealign.Center)
	if !titlealign.Valid(titleAlign) {
		fields["titleAlign"] = []string{"titleAlign must be 'left', 'center' or 'right'"}
	}
	if errs := ValidateImages(images); len(errs) > 0 {
		fields["images"] = errs
	}
	facts = facts.normalize()
	if err := facts.validate(); err != nil {
		return nil, err
	}

	if len(fields) > 0 {
		return nil, apperr.NewValidationError("validation failed", fields)
	}

	if len(description) == 0 {
		description = json.RawMessage(`{}`)
	}
	if images == nil {
		images = []ImageAsset{}
	}

	now := time.Now()
	return &Project{
		title:             title,
		titleAlign:        titleAlign,
		slug:              slug,
		description:       description,
		images:            images,
		isFeatured:        isFeatured,
		isPublished:       isPublished,
		metaTitle:         metaTitle,
		metaDescription:   metaDescription,
		orderIndex:        orderIndex,
		projectTypeID:     projectTypeID,
		clientName:        clientName,
		location:          location,
		completedAt:       completedAt,
		testimonialQuote:  testimonialQuote,
		testimonialAuthor: testimonialAuthor,
		facts:             facts,
		createdAt:         now,
		updatedAt:         now,
	}, nil
}

// RehydrateProject reconstructs from a trusted DB row — no validation. Only
// the infrastructure layer should call this.
func RehydrateProject(
	id, title string,
	titleAlign string,
	slug string,
	description json.RawMessage,
	images []ImageAsset,
	isFeatured, isPublished bool,
	metaTitle, metaDescription *string,
	orderIndex int,
	projectTypeID *string,
	clientName, location string,
	completedAt *time.Time,
	testimonialQuote, testimonialAuthor string,
	facts ProjectFacts,
	createdAt, updatedAt time.Time,
	deletedAt *time.Time,
) *Project {
	return &Project{
		id:                id,
		title:             title,
		titleAlign:        titleAlign,
		slug:              slug,
		description:       description,
		images:            images,
		isFeatured:        isFeatured,
		isPublished:       isPublished,
		metaTitle:         metaTitle,
		metaDescription:   metaDescription,
		orderIndex:        orderIndex,
		projectTypeID:     projectTypeID,
		clientName:        clientName,
		location:          location,
		completedAt:       completedAt,
		testimonialQuote:  testimonialQuote,
		testimonialAuthor: testimonialAuthor,
		facts:             facts,
		createdAt:         createdAt,
		updatedAt:         updatedAt,
		deletedAt:         deletedAt,
	}
}

func (p *Project) ID() string                   { return p.id }
func (p *Project) Title() string                { return p.title }
func (p *Project) TitleAlign() string           { return p.titleAlign }
func (p *Project) Slug() string                 { return p.slug }
func (p *Project) Description() json.RawMessage { return p.description }
func (p *Project) Images() []ImageAsset         { return p.images }
func (p *Project) IsFeatured() bool             { return p.isFeatured }
func (p *Project) IsPublished() bool            { return p.isPublished }
func (p *Project) MetaTitle() *string           { return p.metaTitle }
func (p *Project) MetaDescription() *string     { return p.metaDescription }
func (p *Project) OrderIndex() int              { return p.orderIndex }
func (p *Project) ProjectTypeID() *string       { return p.projectTypeID }
func (p *Project) ClientName() string           { return p.clientName }
func (p *Project) Location() string             { return p.location }
func (p *Project) CompletedAt() *time.Time      { return p.completedAt }
func (p *Project) TestimonialQuote() string     { return p.testimonialQuote }
func (p *Project) TestimonialAuthor() string    { return p.testimonialAuthor }
func (p *Project) Facts() ProjectFacts          { return p.facts }
func (p *Project) CreatedAt() time.Time         { return p.createdAt }
func (p *Project) UpdatedAt() time.Time         { return p.updatedAt }
func (p *Project) DeletedAt() *time.Time        { return p.deletedAt }

func (p *Project) IsDeleted() bool {
	return p.deletedAt != nil
}

func (p *Project) Reorder(orderIndex int) {
	p.orderIndex = orderIndex
	p.updatedAt = time.Now()
}

// Update applies a partial edit from a form submission: only non-nil fields
// in input are validated and set — see internal/branch/domain/types.go's
// identical Update(input) for the original pattern this mirrors (per
// CLAUDE.md's lazy-consolidation rule: fold this in whenever the entity is
// touched anyway, here for adding TitleAlign). Validates and applies in the
// same order the fields appeared in the old per-field UpdateX() calls from
// application.UpdateProject, failing fast on the first invalid field.
//
// OrderIndex goes through Reorder rather than setting orderIndex directly,
// so drag-drop reorder (application.UpdateProjectOrder) and the edit form
// share one path for that field.
func (p *Project) Update(input UpdateProjectInput) error {
	// changed tracks whether any field below actually mutated p, so a no-op
	// call leaves updatedAt untouched — matching the old per-field UpdateX()
	// behavior. OrderIndex is excluded: Reorder bumps updatedAt itself.
	changed := false

	if input.Title != nil {
		if errs := validateTitle(*input.Title); len(errs) > 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"title": errs})
		}
		p.title = *input.Title
		changed = true
	}
	if input.TitleAlign != nil {
		if !titlealign.Valid(*input.TitleAlign) {
			return apperr.NewValidationError("validation failed", map[string][]string{"titleAlign": {"titleAlign must be 'left', 'center' or 'right'"}})
		}
		p.titleAlign = *input.TitleAlign
		changed = true
	}
	if input.Slug != nil {
		if errs := validateSlug(*input.Slug); len(errs) > 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"slug": errs})
		}
		p.slug = *input.Slug
		changed = true
	}
	if input.Description != nil {
		description := input.Description
		if len(description) == 0 {
			description = json.RawMessage(`{}`)
		}
		p.description = description
		changed = true
	}
	if input.Images != nil {
		if errs := ValidateImages(input.Images); len(errs) > 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"images": errs})
		}
		p.images = input.Images
		changed = true
	}
	if input.IsFeatured != nil {
		p.isFeatured = *input.IsFeatured
		changed = true
	}
	if input.IsPublished != nil {
		p.isPublished = *input.IsPublished
		changed = true
	}
	if input.MetaTitle != nil {
		if errs := seo.ValidateMetaTitle(input.MetaTitle); len(errs) > 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"metaTitle": errs})
		}
		p.metaTitle = input.MetaTitle
		changed = true
	}
	if input.MetaDescription != nil {
		if errs := seo.ValidateMetaDescription(input.MetaDescription); len(errs) > 0 {
			return apperr.NewValidationError("validation failed", map[string][]string{"metaDescription": errs})
		}
		p.metaDescription = input.MetaDescription
		changed = true
	}
	if input.OrderIndex != nil {
		p.Reorder(*input.OrderIndex)
	}
	if input.ProjectTypeID != nil {
		p.projectTypeID = input.ProjectTypeID
		changed = true
	}
	if input.ClientName != nil {
		p.clientName = *input.ClientName
		changed = true
	}
	if input.Location != nil {
		p.location = *input.Location
		changed = true
	}
	if input.CompletedAt != nil {
		p.completedAt = input.CompletedAt
		changed = true
	}
	if input.TestimonialQuote != nil || input.TestimonialAuthor != nil {
		if input.TestimonialQuote != nil {
			p.testimonialQuote = *input.TestimonialQuote
		}
		if input.TestimonialAuthor != nil {
			p.testimonialAuthor = *input.TestimonialAuthor
		}
		changed = true
	}

	if input.Facts != nil {
		facts := input.Facts.normalize()
		if err := facts.validate(); err != nil {
			return err
		}
		p.facts = facts
		changed = true
	}

	if changed {
		p.updatedAt = time.Now()
	}
	return nil
}

func (p *Project) MarkDeleted(deletedAt time.Time) {
	p.deletedAt = &deletedAt
}

func (p *Project) Restore() {
	p.deletedAt = nil
	p.updatedAt = time.Now()
}

func validateTitle(title string) []string {
	var errs []string
	if title == "" {
		errs = append(errs, "title is required")
	} else if utf8.RuneCountInString(title) > 200 {
		errs = append(errs, "title must not exceed 200 characters")
	}
	return errs
}

func validateSlug(slug string) []string {
	var errs []string
	if slug == "" {
		errs = append(errs, "slug is required")
	} else if utf8.RuneCountInString(slug) > 200 {
		errs = append(errs, "slug must not exceed 200 characters")
	}
	return errs
}

// ValidateCondition enforces the product_condition Postgres enum's two
// allowed values — same rule internal/product/domain/types.go's
// validateCondition uses for the identical enum.
func ValidateCondition(condition string) []string {
	if condition != "new" && condition != "used" {
		return []string{"condition must be 'new' or 'used'"}
	}
	return nil
}

type CreateProjectInput struct {
	Title             string
	TitleAlign        string
	Slug              string
	Description       json.RawMessage
	Images            []ImageAsset
	IsFeatured        bool
	IsPublished       bool
	MetaTitle         *string
	MetaDescription   *string
	OrderIndex        int
	ProjectTypeID     *string
	ServiceIDs        []string
	Categories        []CategoryCondition
	ClientName        string
	Location          string
	CompletedAt       *time.Time
	TestimonialQuote  string
	TestimonialAuthor string
	Facts             ProjectFacts
}

type UpdateProjectInput struct {
	ID              string
	Title           *string
	TitleAlign      *string
	Slug            *string
	Description     json.RawMessage
	Images          []ImageAsset
	IsFeatured      *bool
	IsPublished     *bool
	MetaTitle       *string
	MetaDescription *string
	OrderIndex      *int
	ProjectTypeID   *string
	// ServiceIDs/Categories: nil means "leave relations untouched", a
	// non-nil pointer (including one pointing at an empty slice) means
	// "replace all relations with this set" — mirrors the TS repository's
	// `if (input.serviceIds !== undefined)` / `if (input.categories !==
	// undefined)` distinction between "field omitted" and "field sent
	// empty" exactly (see modules/project/infrastructure/projectRepo.ts).
	ServiceIDs        *[]string
	Categories        *[]CategoryCondition
	ClientName        *string
	Location          *string
	CompletedAt       *time.Time
	TestimonialQuote  *string
	TestimonialAuthor *string
	// Facts nil leaves the typed facts untouched; non-nil replaces them as a
	// whole (so a number can be cleared by sending it nil).
	Facts *ProjectFacts
}

type ProjectFilter struct {
	ProjectTypeID  *string
	CategorySlug   *string
	CategorySlugs  []string
	ServiceSlug    *string
	ServiceSlugs   []string
	ExcludeID      *string
	IsPublished    *bool
	IsFeatured     *bool
	Search         string
	Limit          int
	Offset         int
	IncludeDeleted bool
	OrderBy        string // "orderIndex" | "createdAt" | "title"
	OrderDirection string // "asc" | "desc"
}

// CategoryRef is the {id, name, slug} shape returned by
// GetCategoriesByProjectTypeID — deliberately not domain.ProjectCategory
// (that carries condition/group/pricing this query never needs).
type CategoryRef struct {
	ID   string
	Name string
	Slug string
}

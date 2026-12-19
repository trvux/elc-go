package presentation

import (
	"encoding/json"
	"time"

	"github.com/u-huey/elc-go/internal/category/domain"
)

type groupRefResponse struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Slug            string  `json:"slug"`
	ImageURL        *string `json:"image_url"`
	MetaTitle       *string `json:"meta_title"`
	MetaDescription *string `json:"meta_description"`
	IsFeatured      bool    `json:"is_featured"`
	IsHidden        bool    `json:"is_hidden"`
	OrderIndex      int     `json:"order_index"`
}

type categoryResponse struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Slug            string            `json:"slug"`
	GroupID         *string           `json:"group_id"`
	Group           *groupRefResponse `json:"group"`
	ImageURL        *string           `json:"image_url"`
	MetaTitle       *string           `json:"meta_title"`
	MetaDescription *string           `json:"meta_description"`
	IsFeatured      bool              `json:"is_featured"`
	IsHidden        bool              `json:"is_hidden"`
	OrderIndex      int               `json:"order_index"`
	Content         json.RawMessage   `json:"content"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	DeletedAt       *time.Time        `json:"deleted_at"`
}

func toCategoryResponse(c *domain.CategoryWithRelations) categoryResponse {
	var group *groupRefResponse
	if c.Group != nil {
		group = &groupRefResponse{
			ID:              c.Group.ID,
			Name:            c.Group.Name,
			Slug:            c.Group.Slug,
			ImageURL:        c.Group.ImageURL,
			MetaTitle:       c.Group.MetaTitle,
			MetaDescription: c.Group.MetaDescription,
			IsFeatured:      c.Group.IsFeatured,
			IsHidden:        c.Group.IsHidden,
			OrderIndex:      c.Group.OrderIndex,
		}
	}

	return categoryResponse{
		ID:              c.ID(),
		Name:            c.Name(),
		Slug:            c.Slug(),
		GroupID:         c.GroupID(),
		Group:           group,
		ImageURL:        c.ImageURL(),
		MetaTitle:       c.MetaTitle(),
		MetaDescription: c.MetaDescription(),
		IsFeatured:      c.IsFeatured(),
		IsHidden:        c.IsHidden(),
		OrderIndex:      c.OrderIndex(),
		Content:         c.Content(),
		CreatedAt:       c.CreatedAt(),
		UpdatedAt:       c.UpdatedAt(),
		DeletedAt:       c.DeletedAt(),
	}
}

func toCategoryResponseList(categories []*domain.CategoryWithRelations) []categoryResponse {
	result := make([]categoryResponse, len(categories))
	for i, c := range categories {
		result[i] = toCategoryResponse(c)
	}
	return result
}

// toBareCategoryResponse renders a plain *domain.Category (no group join) —
// used by Create/Update, which don't re-fetch the joined shape.
func toBareCategoryResponse(c *domain.Category) categoryResponse {
	return toCategoryResponse(&domain.CategoryWithRelations{Category: c})
}

type createCategoryRequest struct {
	Name            string          `json:"name"`
	Slug            string          `json:"slug"`
	GroupID         *string         `json:"group_id"`
	ImageURL        *string         `json:"image_url"`
	MetaTitle       *string         `json:"meta_title"`
	MetaDescription *string         `json:"meta_description"`
	IsFeatured      bool            `json:"is_featured"`
	IsHidden        bool            `json:"is_hidden"`
	OrderIndex      int             `json:"order_index"`
	Content         json.RawMessage `json:"content"`
}

type updateCategoryRequest struct {
	Name            *string         `json:"name"`
	Slug            *string         `json:"slug"`
	GroupID         *string         `json:"group_id"`
	ImageURL        *string         `json:"image_url"`
	MetaTitle       *string         `json:"meta_title"`
	MetaDescription *string         `json:"meta_description"`
	IsFeatured      *bool           `json:"is_featured"`
	IsHidden        *bool           `json:"is_hidden"`
	OrderIndex      *int            `json:"order_index"`
	Content         json.RawMessage `json:"content"`
}

package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Tag struct {
	ID        uuid.UUID      `gorm:"type:uuid;default:uuidv7();primaryKey"`
	Name      string         `gorm:"type:varchar(100);unique;not null"`
	CreatedAt time.Time      `gorm:"autoCreateTime"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
	// normalized_name has no Go field on purpose, as in Ingredient: it is a
	// generated column with a unique index. See metadata-service's
	// PreventDuplicates.
}

func (t Tag) ConvertToDTO() TagDTO {
	return TagDTO{
		ID:   t.ID,
		Name: t.Name,
	}
}

func (t Tag) ConvertAllToDTO(tags []Tag) []TagDTO {
	var data []TagDTO

	for _, tag := range tags {
		data = append(data, tag.ConvertToDTO())
	}

	return data
}

type TagDTO struct {
	ID   uuid.UUID `json:"id,omitempty" binding:"uuid"` // ID can be omitted for create operations
	Name string    `json:"name" binding:"required,min=1,max=100"`
	// RecipeCount is only set in the tag list of an admin, because it includes
	// private recipes. Read-only.
	RecipeCount *int64 `json:"recipe_count,omitempty"`
}

func (t TagDTO) ConvertFromDTO() Tag {
	return Tag{
		ID:   t.ID,
		Name: t.Name,
	}
}

func (t TagDTO) ConvertAllFromDTO(tags []TagDTO) []Tag {
	var data []Tag

	for _, tag := range tags {
		data = append(data, tag.ConvertFromDTO())
	}

	return data
}

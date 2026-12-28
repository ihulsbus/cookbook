package models

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type Amount struct {
	RecipeID     uuid.UUID `gorm:"primaryKey"`
	IngredientID uuid.UUID `gorm:"primaryKey"`
	// Section is the heading the ingredient is listed under, or "" for none.
	// A recipe can use an ingredient once in every section.
	Section string `gorm:"primaryKey" json:"Section"`
	// 0 means that no amount is given, as in "icing sugar, for dusting".
	//
	// Exact decimal, not a float: precision matters down to e.g. 0.0025g
	// of an additive. Never convert through float64.
	Quantity decimal.Decimal `gorm:"type:numeric(12,4);not null" json:"Quantity" swaggertype:"string"`
	UnitID   uuid.NullUUID   `gorm:"type:uuid" json:"UnitID"`
	Unit     Unit            `gorm:"references:ID"`
	Note     string          `json:"Note"`
	Position int             `json:"Position"`
	Optional bool            `json:"Optional"`
}

func (r Amount) ConvertToDTO() AmountDTO {
	return AmountDTO{
		IngredientID: r.IngredientID,
		Section:      r.Section,
		Quantity:     r.Quantity,
		UnitID:       r.UnitID,
		Note:         r.Note,
		Position:     r.Position,
		Optional:     r.Optional,
	}
}

func (r Amount) ConvertAllToDTO(recipeIngredients []Amount) []AmountDTO {
	var data []AmountDTO

	for _, ri := range recipeIngredients {
		data = append(data, ri.ConvertToDTO())
	}

	return data
}

type AmountDTO struct {
	IngredientID uuid.UUID       `json:"ingredientID" example:"23582396-12a3-425b-a597-8a22052823da"`
	Section      string          `json:"section,omitempty" example:"For the topping"`
	Quantity     decimal.Decimal `json:"quantity" swaggertype:"string" example:"0.0025"`
	UnitID       uuid.NullUUID   `json:"unitID" swaggertype:"string"`
	Note         string          `json:"note,omitempty" example:"finely chopped"`
	Position     int             `json:"position" example:"0"`
	Optional     bool            `json:"optional" example:"false"`
}

func (r AmountDTO) ConvertFromDTO() Amount {
	return Amount{
		IngredientID: r.IngredientID,
		Section:      r.Section,
		Quantity:     r.Quantity,
		UnitID:       r.UnitID,
		Note:         r.Note,
		Position:     r.Position,
		Optional:     r.Optional,
	}
}

func (r AmountDTO) ConvertAllFromDTO(recipeIngredients []AmountDTO) []Amount {
	var data []Amount

	for _, ri := range recipeIngredients {
		data = append(data, ri.ConvertFromDTO())
	}

	return data
}

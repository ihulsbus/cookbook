package services

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// compensationTimeout bounds removing a half-created recipe.
const compensationTimeout = 15 * time.Second

// RecipeWriter writes recipes to recipe-service.
type RecipeWriter interface {
	Create(ctx context.Context, recipe m.RecipeDTO) (m.RecipeDTO, error)
	Update(ctx context.Context, id uuid.UUID, recipe m.RecipeDTO) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// AmountWriter replaces a recipe's amounts.
type AmountWriter interface {
	ReplaceAmounts(ctx context.Context, recipeID uuid.UUID, amounts []m.AmountDTO) error
}

// InstructionWriter replaces a recipe's steps.
type InstructionWriter interface {
	ReplaceInstructions(ctx context.Context, recipeID uuid.UUID, instructions []m.InstructionDTO) error
}

// MetadataWriter replaces a recipe's metadata.
type MetadataWriter interface {
	ReplaceMetadata(ctx context.Context, recipeID uuid.UUID, metadata m.RecipeMetadataDTO) error
}

// SaveService writes a whole recipe across services as an orchestrated saga.
type SaveService struct {
	Recipes      RecipeWriter
	Ingredients  AmountWriter
	Instructions InstructionWriter
	Metadata     MetadataWriter
	Logger       m.LoggerInterface
}

// step saves one part of a recipe. Every step replaces its part completely,
// so running it again after an unclear failure is safe.
type step struct {
	part Part
	skip bool
	run  func(ctx context.Context, recipeID uuid.UUID) error
}

func (s *SaveService) steps(input RecipeInput) []step {
	return []step{
		{PartIngredients, input.Ingredients == nil, func(ctx context.Context, id uuid.UUID) error {
			return s.Ingredients.ReplaceAmounts(ctx, id, amountDTOs(input.Ingredients))
		}},
		{PartInstructions, input.Instructions == nil, func(ctx context.Context, id uuid.UUID) error {
			return s.Instructions.ReplaceInstructions(ctx, id, instructionDTOs(input.Instructions))
		}},
		{PartMetadata, input.Metadata == nil, func(ctx context.Context, id uuid.UUID) error {
			metadata := *input.Metadata
			metadata.RecipeID = id
			if metadata.ServingCount == 0 {
				metadata.ServingCount = input.ServingCount
			}
			return s.Metadata.ReplaceMetadata(ctx, id, metadata)
		}},
	}
}

// Create stores a new recipe: the recipe itself first, then its parts in
// order. If a part fails, the recipe is deleted again, which hides the parts
// already written, and the returned *SaveError names the failed step. The
// deleted recipe ends up in the owner's trash like any other.
//
// A refusal by recipe-service is returned as is; nothing was written then.
func (s *SaveService) Create(ctx context.Context, input RecipeInput) (SaveResult, error) {
	if err := input.validateCreate(); err != nil {
		return SaveResult{}, err
	}

	steps := s.steps(input)

	recipe, err := s.Recipes.Create(ctx, recipeDTO(input))
	if err != nil {
		if _, refused := refusal(err); refused {
			return SaveResult{}, err
		}
		return SaveResult{}, s.recipeFailed(ctx, steps, nil, err)
	}

	result := SaveResult{RecipeID: &recipe.ID, Parts: []PartResult{{Part: PartRecipe, Status: StatusSaved}}}
	for i, step := range steps {
		if step.skip {
			result.Parts = append(result.Parts, PartResult{Part: step.part, Status: StatusSkipped})
			continue
		}

		if err := step.run(ctx, recipe.ID); err != nil {
			result.Parts = append(result.Parts, s.failed(ctx, recipe.ID, step.part, err))
			result.Parts = append(result.Parts, notAttempted(steps[i+1:])...)
			result.Error = "the recipe could not be saved"
			result.FailedStep = step.part

			rolledBack := s.compensate(ctx, recipe.ID)
			result.RolledBack = &rolledBack
			if rolledBack {
				result.RecipeID = nil
			}
			return SaveResult{}, &SaveError{Result: result}
		}
		result.Parts = append(result.Parts, PartResult{Part: step.part, Status: StatusSaved})
	}

	return result, nil
}

// compensate deletes a half-created recipe and reports whether it is gone. It
// runs on even when the caller has disconnected, since that is one of the
// reasons a step fails.
func (s *SaveService) compensate(ctx context.Context, id uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), compensationTimeout)
	defer cancel()

	if err := s.Recipes.Delete(ctx, id); err != nil {
		hh.LogWithRequestID(ctx, s.Logger).Errorf("could not roll back incomplete recipe %s: %v", id, err)
		return false
	}
	return true
}

// Update changes an existing recipe. The recipe itself goes first and decides
// access; its refusal is returned as is with nothing written. The remaining
// parts are independent, so each is attempted even if another fails, and a
// *SaveError reports the outcome per part. There is no rollback: sending the
// same request again completes the update.
func (s *SaveService) Update(ctx context.Context, id uuid.UUID, input RecipeInput) (SaveResult, error) {
	if err := input.validate(); err != nil {
		return SaveResult{}, err
	}

	steps := s.steps(input)

	if err := s.Recipes.Update(ctx, id, recipeDTO(input)); err != nil {
		if _, refused := refusal(err); refused {
			return SaveResult{}, err
		}
		return SaveResult{}, s.recipeFailed(ctx, steps, &id, err)
	}

	outcomes := make([]PartResult, len(steps))
	var wg sync.WaitGroup
	for i, step := range steps {
		if step.skip {
			outcomes[i] = PartResult{Part: step.part, Status: StatusSkipped}
			continue
		}
		wg.Go(func() {
			if err := step.run(ctx, id); err != nil {
				outcomes[i] = s.failed(ctx, id, step.part, err)
				return
			}
			outcomes[i] = PartResult{Part: step.part, Status: StatusSaved}
		})
	}
	wg.Wait()

	result := SaveResult{
		RecipeID: &id,
		Parts:    append([]PartResult{{Part: PartRecipe, Status: StatusSaved}}, outcomes...),
	}
	for _, outcome := range outcomes {
		if outcome.Status == StatusFailed {
			result.Error = "the recipe was only partly saved; send the same request again to complete it"
			result.FailedStep = outcome.Part
			return SaveResult{}, &SaveError{Result: result}
		}
	}
	return result, nil
}

// recipeFailed reports that the first step failed, so no other was tried.
func (s *SaveService) recipeFailed(ctx context.Context, steps []step, id *uuid.UUID, err error) error {
	hh.LogWithRequestID(ctx, s.Logger).Errorf("save failed at %s: %v", PartRecipe, err)
	return &SaveError{Result: SaveResult{
		RecipeID:   id,
		Parts:      append([]PartResult{{Part: PartRecipe, Status: StatusFailed, Error: "service unavailable"}}, notAttempted(steps)...),
		Error:      "the recipe could not be saved",
		FailedStep: PartRecipe,
	}}
}

func (s *SaveService) failed(ctx context.Context, id uuid.UUID, part Part, err error) PartResult {
	hh.LogWithRequestID(ctx, s.Logger).Errorf("saving %s of recipe %s failed: %v", part, id, err)

	message, refused := refusal(err)
	if !refused {
		message = "service unavailable"
	}
	return PartResult{Part: part, Status: StatusFailed, Error: message}
}

func notAttempted(steps []step) []PartResult {
	results := make([]PartResult, len(steps))
	for i, step := range steps {
		status := StatusNotAttempted
		if step.skip {
			status = StatusSkipped
		}
		results[i] = PartResult{Part: step.part, Status: status}
	}
	return results
}

// validateCreate also requires the fields recipe-service insists on, which it
// would otherwise report as a server error.
func (r RecipeInput) validateCreate() error {
	switch {
	case r.Name == "":
		return invalid("name is required")
	case r.Description == "":
		return invalid("description is required")
	case r.ServingCount == 0:
		return invalid("serving_count is required")
	}
	return r.validate()
}

// validate rejects input that a later step would refuse, before anything is
// written.
func (r RecipeInput) validate() error {
	if r.ServingCount < 0 {
		return invalid("serving_count must not be negative")
	}
	if r.Visibility != "" && !r.Visibility.Valid() {
		return invalid("visibility is invalid")
	}

	type use struct {
		ingredientID uuid.UUID
		section      string
	}
	seen := make(map[use]struct{}, len(r.Ingredients))
	for i, line := range r.Ingredients {
		switch {
		case line.IngredientID == uuid.Nil:
			return invalid("ingredients[%d]: ingredient_id is required", i)
		case line.UnitID.UUID == uuid.Nil && (line.UnitID.Valid || !line.Quantity.IsZero()):
			return invalid("ingredients[%d]: unit_id is required", i)
		case line.Quantity.IsNegative():
			return invalid("ingredients[%d]: quantity must not be negative", i)
		case utf8.RuneCountInString(line.Section) > maxSectionLength:
			return invalid("ingredients[%d]: section must not be longer than %d characters", i, maxSectionLength)
		}
		key := use{line.IngredientID, strings.TrimSpace(line.Section)}
		if _, duplicate := seen[key]; duplicate {
			return invalid("ingredients[%d]: ingredient_id is used more than once in the same section", i)
		}
		seen[key] = struct{}{}
	}

	for i, step := range r.Instructions {
		if step.Description == "" {
			return invalid("instructions[%d]: description is required", i)
		}
	}

	if r.Metadata != nil {
		switch {
		case r.Metadata.CuisineType.ID == uuid.Nil:
			return invalid("metadata: cuisine_type.id is required")
		case r.Metadata.DifficultyLevel.ID == uuid.Nil:
			return invalid("metadata: difficulty_level.id is required")
		}
		for i, category := range r.Metadata.Categories {
			if category.ID == uuid.Nil {
				return invalid("metadata: categories[%d].id is required", i)
			}
		}
		for i, tag := range r.Metadata.Tags {
			if tag.ID == uuid.Nil {
				return invalid("metadata: tags[%d].id is required", i)
			}
		}
	}

	return nil
}

func recipeDTO(input RecipeInput) m.RecipeDTO {
	return m.RecipeDTO{
		Name:         input.Name,
		Description:  input.Description,
		ServingCount: input.ServingCount,
		Visibility:   input.Visibility,
		Source:       input.Source,
	}
}

func amountDTOs(lines []IngredientLine) []m.AmountDTO {
	amounts := make([]m.AmountDTO, len(lines))
	for i, line := range lines {
		amounts[i] = m.AmountDTO{
			IngredientID: line.IngredientID,
			Section:      strings.TrimSpace(line.Section),
			Quantity:     line.Quantity,
			UnitID:       line.UnitID,
			Note:         line.Note,
			Position:     line.Position,
			Optional:     line.Optional,
		}
	}
	return amounts
}

func instructionDTOs(steps []InstructionStep) []m.InstructionDTO {
	instructions := make([]m.InstructionDTO, len(steps))
	for i, step := range steps {
		instructions[i] = m.InstructionDTO{
			Sequence:    step.Sequence,
			Description: step.Description,
			MediaID:     step.MediaID,
		}
	}
	return instructions
}

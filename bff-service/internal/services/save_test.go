package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func someID() uuid.NullUUID { return uuid.NullUUID{UUID: uuid.New(), Valid: true} }

func validInput() RecipeInput {
	return RecipeInput{
		Name: "bread", Description: "simple", ServingCount: 2,
		Ingredients:  []IngredientLine{{IngredientID: uuid.New(), UnitID: someID(), Quantity: decimal.NewFromInt(500), Position: 1, Note: "sifted"}},
		Instructions: []InstructionStep{{ID: uuid.New(), Sequence: 1, Description: "knead"}},
		Metadata: &m.RecipeMetadataDTO{
			CuisineType: m.CuisineTypeDTO{ID: uuid.New()}, DifficultyLevel: m.DifficultyLevelDTO{ID: uuid.New()},
		},
	}
}

func statuses(results []PartResult) map[Part]PartStatus {
	found := map[Part]PartStatus{}
	for _, result := range results {
		found[result.Part] = result.Status
	}
	return found
}

func saveBackend(failures map[string]error) *backend {
	return &backend{recipe: m.RecipeDTO{ID: uuid.New()}, fail: failures}
}

func TestCreate_SavesInOrder(t *testing.T) {
	t.Parallel()
	b := saveBackend(nil)

	got, err := b.saver().Create(context.Background(), validInput())

	require.NoError(t, err)
	assert.Equal(t, b.recipe.ID, *got.RecipeID)
	assert.Equal(t, []string{"create", "save amounts", "save instructions", "save metadata"}, b.calls)
	assert.Equal(t, map[Part]PartStatus{PartRecipe: StatusSaved, PartIngredients: StatusSaved, PartInstructions: StatusSaved, PartMetadata: StatusSaved}, statuses(got.Parts))
	assert.Equal(t, "sifted", b.savedAmounts[0].Note)
	assert.Equal(t, uuid.Nil, b.savedSteps[0].ID, "client IDs must not be passed on")
	assert.Equal(t, b.recipe.ID, b.savedMetadata.RecipeID)
	assert.Equal(t, 2, b.savedMetadata.ServingCount)
}

func TestCreate_AbsentPartsAreSkipped(t *testing.T) {
	t.Parallel()
	b := saveBackend(nil)

	got, err := b.saver().Create(context.Background(), RecipeInput{Name: "a", Description: "b", ServingCount: 1})

	require.NoError(t, err)
	assert.Equal(t, []string{"create"}, b.calls)
	assert.Equal(t, StatusSkipped, statuses(got.Parts)[PartMetadata])
}

func TestCreate_Compensation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		failures     map[string]error
		wantStep     Part
		wantRollback bool
		wantStatus   map[Part]PartStatus
		wantMessage  string
	}{
		{
			name: "first part fails", failures: map[string]error{"save amounts": errDown},
			wantStep: PartIngredients, wantRollback: true, wantMessage: "service unavailable",
			wantStatus: map[Part]PartStatus{PartRecipe: StatusSaved, PartIngredients: StatusFailed, PartInstructions: StatusNotAttempted, PartMetadata: StatusNotAttempted},
		},
		{
			name: "last part is refused", failures: map[string]error{"save metadata": errForbidden},
			wantStep: PartMetadata, wantRollback: true, wantMessage: "insufficient permissions",
			wantStatus: map[Part]PartStatus{PartRecipe: StatusSaved, PartIngredients: StatusSaved, PartInstructions: StatusSaved, PartMetadata: StatusFailed},
		},
		{
			name: "rollback fails too", failures: map[string]error{"save instructions": errDown, "delete": errDown},
			wantStep: PartInstructions, wantMessage: "service unavailable",
			wantStatus: map[Part]PartStatus{PartRecipe: StatusSaved, PartIngredients: StatusSaved, PartInstructions: StatusFailed, PartMetadata: StatusNotAttempted},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := saveBackend(tt.failures)

			_, err := b.saver().Create(context.Background(), validInput())

			var failure *SaveError
			require.ErrorAs(t, err, &failure)
			result := failure.Result
			assert.Equal(t, tt.wantStep, result.FailedStep)
			assert.Equal(t, tt.wantRollback, *result.RolledBack)
			assert.Equal(t, tt.wantStatus, statuses(result.Parts))
			assert.Equal(t, "delete", b.calls[len(b.calls)-1])
			assert.Equal(t, result.Error, err.Error())
			for _, part := range result.Parts {
				if part.Status == StatusFailed {
					assert.Equal(t, tt.wantMessage, part.Error)
				}
			}
			if tt.wantRollback {
				assert.Nil(t, result.RecipeID)
			} else {
				assert.Equal(t, b.recipe.ID, *result.RecipeID, "the client must learn about the leftover")
			}
		})
	}
}

// A caller that disconnects makes the next step fail. The rollback must not be
// cancelled along with it.
func TestCreate_RollsBackAfterDisconnect(t *testing.T) {
	t.Parallel()
	b := saveBackend(map[string]error{"save amounts": context.Canceled})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := b.saver().Create(ctx, validInput())

	assert.Error(t, err)
	assert.Contains(t, b.calls, "delete")
	assert.NoError(t, b.deleteCtxError)
}

func TestSave_RecipeStepFails(t *testing.T) {
	t.Parallel()

	run := map[string]func(b *backend) error{
		"create": func(b *backend) error {
			_, err := b.saver().Create(context.Background(), validInput())
			return err
		},
		"update": func(b *backend) error {
			_, err := b.saver().Update(context.Background(), b.recipe.ID, validInput())
			return err
		},
	}

	for name, save := range run {
		t.Run(name+" refused", func(t *testing.T) {
			t.Parallel()
			b := saveBackend(map[string]error{name: errNotFound})

			assert.ErrorIs(t, save(b), errNotFound)
			assert.Equal(t, []string{name}, b.calls)
		})
		t.Run(name+" unavailable", func(t *testing.T) {
			t.Parallel()
			b := saveBackend(map[string]error{name: errDown})

			var failure *SaveError
			require.ErrorAs(t, save(b), &failure)
			assert.Equal(t, PartRecipe, failure.Result.FailedStep)
			assert.Equal(t, StatusNotAttempted, statuses(failure.Result.Parts)[PartMetadata])
			assert.Equal(t, []string{name}, b.calls)
		})
	}
}

func TestUpdate_ReportsEveryPart(t *testing.T) {
	t.Parallel()
	b := saveBackend(map[string]error{"save amounts": errDown})

	_, err := b.saver().Update(context.Background(), b.recipe.ID, validInput())

	var failure *SaveError
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, map[Part]PartStatus{PartRecipe: StatusSaved, PartIngredients: StatusFailed, PartInstructions: StatusSaved, PartMetadata: StatusSaved}, statuses(failure.Result.Parts))
	assert.Equal(t, b.recipe.ID, *failure.Result.RecipeID)
	assert.Nil(t, failure.Result.RolledBack)
	assert.NotContains(t, b.calls, "delete")

	b.fail = nil
	got, err := b.saver().Update(context.Background(), b.recipe.ID, validInput())
	require.NoError(t, err, "the same request must complete the update")
	assert.Empty(t, got.Error)
}

func TestUpdate_SectionsAndNoAmount(t *testing.T) {
	t.Parallel()
	b := saveBackend(nil)
	butter := uuid.New()
	lines := []IngredientLine{
		{IngredientID: butter, UnitID: someID(), Quantity: decimal.NewFromInt(50)},
		{IngredientID: butter, UnitID: someID(), Quantity: decimal.NewFromInt(100), Section: " For the topping "},
		{IngredientID: uuid.New(), Section: strings.Repeat("é", maxSectionLength)},
	}

	_, err := b.saver().Update(context.Background(), b.recipe.ID, RecipeInput{Ingredients: lines})

	require.NoError(t, err)
	require.Len(t, b.savedAmounts, 3)
	assert.Empty(t, b.savedAmounts[0].Section)
	assert.Equal(t, "For the topping", b.savedAmounts[1].Section)
	assert.False(t, b.savedAmounts[2].UnitID.Valid)
	assert.True(t, b.savedAmounts[2].Quantity.IsZero())
}

// Absent means "leave alone", an empty list means "clear".
func TestUpdate_AbsentVersusEmpty(t *testing.T) {
	t.Parallel()
	b := saveBackend(nil)

	got, err := b.saver().Update(context.Background(), b.recipe.ID, RecipeInput{Ingredients: []IngredientLine{}})

	require.NoError(t, err)
	assert.Equal(t, []string{"update", "save amounts"}, b.calls)
	assert.NotNil(t, b.savedAmounts)
	assert.Empty(t, b.savedAmounts)
	assert.Equal(t, StatusSkipped, statuses(got.Parts)[PartInstructions])
}

func TestValidation(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*RecipeInput){
		"name is required":                                               func(r *RecipeInput) { r.Name = "" },
		"description is required":                                        func(r *RecipeInput) { r.Description = "" },
		"serving_count is required":                                      func(r *RecipeInput) { r.ServingCount = 0 },
		"serving_count must not be negative":                             func(r *RecipeInput) { r.ServingCount = -1 },
		"visibility is invalid":                                          func(r *RecipeInput) { r.Visibility = "everyone" },
		"ingredients[0]: ingredient_id is required":                      func(r *RecipeInput) { r.Ingredients[0].IngredientID = uuid.Nil },
		"ingredients[0]: unit_id is required":                            func(r *RecipeInput) { r.Ingredients[0].UnitID = uuid.NullUUID{} },
		"ingredients[0]: section must not be longer than 100 characters": func(r *RecipeInput) { r.Ingredients[0].Section = strings.Repeat("é", 101) },
		"ingredients[0]: quantity must not be negative":                  func(r *RecipeInput) { r.Ingredients[0].Quantity = decimal.NewFromInt(-1) },
		"ingredients[1]: ingredient_id is used more than once in the same section": func(r *RecipeInput) {
			again := r.Ingredients[0]
			again.Section = " "
			r.Ingredients = append(r.Ingredients, again)
		},
		"instructions[0]: description is required":  func(r *RecipeInput) { r.Instructions[0].Description = "" },
		"metadata: cuisine_type.id is required":     func(r *RecipeInput) { r.Metadata.CuisineType.ID = uuid.Nil },
		"metadata: difficulty_level.id is required": func(r *RecipeInput) { r.Metadata.DifficultyLevel.ID = uuid.Nil },
		"metadata: categories[0].id is required":    func(r *RecipeInput) { r.Metadata.Categories = []m.CategoryDTO{{Name: "new"}} },
		"metadata: tags[0].id is required":          func(r *RecipeInput) { r.Metadata.Tags = []m.TagDTO{{Name: "new"}} },
	}

	for want, breakIt := range tests {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			b := saveBackend(nil)
			input := validInput()
			breakIt(&input)

			_, err := b.saver().Create(context.Background(), input)

			var validation *ValidationError
			require.ErrorAs(t, err, &validation)
			assert.EqualError(t, err, want)
			assert.Empty(t, b.calls, "nothing may be written")
		})
	}

	_, err := saveBackend(nil).saver().Update(context.Background(), uuid.New(), RecipeInput{ServingCount: -1})
	assert.Error(t, err)
}

// The BFF must keep "not in the request" and "remove it" apart, since only
// recipe-service knows the stored source.
func TestRecipeDTO_PassesSourceOn(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]string{
		`{}`:              "",
		`{"source":null}`: `"source":null`,
		`{"source":{"type":"website","url":"https://a.nl"}}`: `"source":{"type":"website","url":"https://a.nl"}`,
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			var input RecipeInput
			require.NoError(t, json.Unmarshal([]byte(body), &input))

			sent, err := json.Marshal(recipeDTO(input))

			require.NoError(t, err)
			if want == "" {
				assert.NotContains(t, string(sent), "source")
				return
			}
			assert.Contains(t, string(sent), want)
		})
	}
}

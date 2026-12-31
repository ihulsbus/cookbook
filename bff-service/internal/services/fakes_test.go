package services

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
)

var (
	errDown      = errors.New("connection refused")
	errNotFound  = &clients.Error{Service: "recipe-service", StatusCode: http.StatusNotFound, Message: "recipe not found"}
	errForbidden = &clients.Error{Service: "metadata-service", StatusCode: http.StatusForbidden, Message: "insufficient permissions"}
)

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

// backend fakes every downstream service. fail makes the named call return an
// error; calls records what was called.
type backend struct {
	recipe       m.RecipeDTO
	page         m.PaginatedResponse[m.RecipeDTO]
	amounts      []m.AmountDTO
	ingredients  []m.IngredientDTO
	units        []m.UnitDTO
	instructions []m.InstructionDTO
	metadata     []m.RecipeMetadataDTO
	images       []m.ImageDataDTO
	names        map[uuid.UUID]string
	matches      []uuid.UUID
	allergens    []m.RecipeAllergensDTO
	// safe and possiblySafe answer an allergen filter without and with unknown.
	safe, possiblySafe []uuid.UUID

	fail map[string]error

	mu             sync.Mutex
	calls          []string
	listed         clients.RecipeQuery
	savedAmounts   []m.AmountDTO
	savedSteps     []m.InstructionDTO
	savedMetadata  m.RecipeMetadataDTO
	deleteCtxError error
}

func (b *backend) call(name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, name)
	return b.fail[name]
}

func (b *backend) Get(context.Context, uuid.UUID) (m.RecipeDTO, error) {
	return b.recipe, b.call("get")
}

func (b *backend) List(_ context.Context, q clients.RecipeQuery) (m.PaginatedResponse[m.RecipeDTO], error) {
	b.listed = q
	return b.page, b.call("list")
}

func (b *backend) Create(context.Context, m.RecipeDTO) (m.RecipeDTO, error) {
	return b.recipe, b.call("create")
}

func (b *backend) Update(context.Context, uuid.UUID, m.RecipeDTO) error { return b.call("update") }

func (b *backend) Delete(ctx context.Context, _ uuid.UUID) error {
	b.deleteCtxError = ctx.Err()
	return b.call("delete")
}

func (b *backend) Amounts(context.Context, uuid.UUID) ([]m.AmountDTO, error) {
	return b.amounts, b.call("amounts")
}

func (b *backend) Ingredients(context.Context, []uuid.UUID) ([]m.IngredientDTO, error) {
	return b.ingredients, b.call("ingredients")
}

func (b *backend) RecipeAllergens(context.Context, []uuid.UUID) ([]m.RecipeAllergensDTO, error) {
	return b.allergens, b.call("allergens")
}

func (b *backend) SearchWithoutAllergens(_ context.Context, filter hh.AllergenFilter) ([]uuid.UUID, error) {
	if filter.IncludeUnknown {
		return b.possiblySafe, b.call("search possibly safe")
	}
	return b.safe, b.call("search safe")
}

func (b *backend) Units(context.Context, []uuid.UUID) ([]m.UnitDTO, error) {
	return b.units, b.call("units")
}

func (b *backend) ReplaceAmounts(_ context.Context, _ uuid.UUID, amounts []m.AmountDTO) error {
	b.savedAmounts = amounts
	return b.call("save amounts")
}

func (b *backend) Instructions(context.Context, uuid.UUID) ([]m.InstructionDTO, error) {
	return b.instructions, b.call("instructions")
}

func (b *backend) ReplaceInstructions(_ context.Context, _ uuid.UUID, steps []m.InstructionDTO) error {
	b.savedSteps = steps
	return b.call("save instructions")
}

func (b *backend) Metadata(context.Context, []uuid.UUID) ([]m.RecipeMetadataDTO, error) {
	return b.metadata, b.call("metadata")
}

func (b *backend) SearchRecipeIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return b.matches, b.call("search")
}

func (b *backend) ReplaceMetadata(_ context.Context, _ uuid.UUID, metadata m.RecipeMetadataDTO) error {
	b.savedMetadata = metadata
	return b.call("save metadata")
}

func (b *backend) RecipeImages(context.Context, []uuid.UUID) ([]m.ImageDataDTO, error) {
	return b.images, b.call("images")
}

func (b *backend) DisplayName(_ context.Context, id uuid.UUID) (string, error) {
	return b.names[id], b.call("user")
}

func (b *backend) reader() *ReadService {
	return &ReadService{Recipes: b, Ingredients: b, Instructions: b, Metadata: b, Images: b, Users: b, Logger: nopLogger{}}
}

func (b *backend) saver() *SaveService {
	return &SaveService{Recipes: b, Ingredients: b, Instructions: b, Metadata: b, Logger: nopLogger{}}
}

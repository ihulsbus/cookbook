package services

import (
	"errors"
	"strings"

	"ingredient-service/internal/services/inuse"
	"ingredient-service/internal/services/invalid"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/shopspring/decimal"
)

type IngredientRepository interface {
	FindAll(pagination m.PaginationRequest, query string) ([]m.Ingredient, int64, error)
	FindGaps(pagination m.PaginationRequest, query string) ([]m.IngredientGap, int64, error)
	FindUnknownAllergens(pagination m.PaginationRequest, query string) ([]m.IngredientGap, int64, error)
	FindByIDs(ids []uuid.UUID) ([]m.Ingredient, error)
	FindSingle(ingredient m.Ingredient) (m.Ingredient, error)
	FindByName(name string) (m.Ingredient, error)
	// See IngredientRepository's doc comments for how "normalized" is computed.
	FindByNormalizedName(name string) (m.Ingredient, error)
	FindSimilar(name string, limit int) ([]m.Ingredient, error)
	FindSuggestions(name string, limit int) ([]m.Ingredient, error)
	Create(ingredient m.Ingredient) (m.Ingredient, error)
	Update(ingredient m.Ingredient, by uuid.UUID) (m.Ingredient, error)
	Delete(ingredient m.Ingredient, by uuid.UUID) error
}

// IngredientUsage counts the recipes whose amounts reference an
// ingredient. Trashed recipes still count: restoring one needs its
// ingredients.
type IngredientUsage interface {
	CountRecipesUsingIngredient(ingredientID uuid.UUID) (int64, error)
}

const (
	// similarityCandidateLimit is how many near-duplicates to surface from
	// the create-time "did you mean ...?" block.
	similarityCandidateLimit = 5
	// suggestionLimit is how many ingredients Suggest returns at most.
	suggestionLimit = 10
)

// factorDecimals is the number of decimals the numeric(10,4) columns keep.
const factorDecimals = 4

// maxFactor is the first value too large for the numeric(10,4) columns.
var maxFactor = decimal.New(1, 6)

type IngredientService struct {
	repo  IngredientRepository
	usage IngredientUsage
}

// NewIngredientService builds an IngredientService. usage is consulted
// before every delete so an ingredient still used by a recipe is kept.
func NewIngredientService(ingredientRepo IngredientRepository, usage IngredientUsage) *IngredientService {
	return &IngredientService{
		repo:  ingredientRepo,
		usage: usage,
	}
}

// FindAll returns a page of the catalog, narrowed to names containing query
// unless it is empty.
func (s IngredientService) FindAll(pagination m.PaginationRequest, query string) (m.PaginatedResponse[m.IngredientDTO], error) {
	ingredients, total, err := s.repo.FindAll(pagination, strings.TrimSpace(query))
	if err != nil {
		return m.PaginatedResponse[m.IngredientDTO]{}, errors.New("internal server error")
	}

	return m.PaginatedResponse[m.IngredientDTO]{
		Data:       m.Ingredient{}.ConvertAllToDTO(ingredients),
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// FindGaps returns a page of the ingredients without a density or weight that
// recipes need, the most needed first, each with the number of those recipes.
// That number includes private recipes, so it is for admins only.
func (s IngredientService) FindGaps(pagination m.PaginationRequest, query string) (m.PaginatedResponse[m.IngredientDTO], error) {
	return gapPage(s.repo.FindGaps, pagination, query)
}

// FindUnknownAllergens is FindGaps for the ingredients with an unknown allergen.
// Its number is that of the recipes that use the ingredient.
func (s IngredientService) FindUnknownAllergens(pagination m.PaginationRequest, query string) (m.PaginatedResponse[m.IngredientDTO], error) {
	return gapPage(s.repo.FindUnknownAllergens, pagination, query)
}

func gapPage(find func(m.PaginationRequest, string) ([]m.IngredientGap, int64, error), pagination m.PaginationRequest, query string) (m.PaginatedResponse[m.IngredientDTO], error) {
	gaps, total, err := find(pagination, strings.TrimSpace(query))
	if err != nil {
		return m.PaginatedResponse[m.IngredientDTO]{}, errors.New("internal server error")
	}

	data := make([]m.IngredientDTO, len(gaps))
	for i, gap := range gaps {
		data[i] = gap.ConvertToDTO()
	}
	return m.PaginatedResponse[m.IngredientDTO]{
		Data:       data,
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// FindByIDs returns the ingredients with the given IDs. Unknown IDs are left out.
func (s IngredientService) FindByIDs(ids []uuid.UUID) ([]m.IngredientDTO, error) {
	ingredients, err := s.repo.FindByIDs(ids)
	if err != nil {
		return nil, errors.New("internal server error")
	}

	return m.Ingredient{}.ConvertAllToDTO(ingredients), nil
}

func (s IngredientService) FindSingle(ingredientDTO m.IngredientDTO) (m.IngredientDTO, error) {

	ingredient, err := s.repo.FindSingle(ingredientDTO.ConvertFromDTO())
	if err != nil {
		switch err.Error() {
		case "not found":
			return m.IngredientDTO{}, err
		default:
			return m.IngredientDTO{}, errors.New("internal server error")
		}
	}

	return ingredient.ConvertToDTO(), nil
}

// Create adds a new ingredient to the shared catalog - any authenticated
// user may do this, not just cookbook-admin. createdBy is recorded for audit.
//
// Two things can block a create, returned via the candidates slice so
// the handler can shape a 409 with "did you mean ...?" data:
//   - "duplicate": the normalized_name already exists (always blocks).
//   - "similar ingredients exist": a near-duplicate exists (pg_trgm
//     similarity > 0.6) but isn't exact; blocks unless force is true.
//
// It returns invalid.Error for a density or weight that cannot be stored,
// whatever force is.
func (s IngredientService) Create(ingredientDTO m.IngredientDTO, createdBy uuid.UUID, force bool) (m.IngredientDTO, []m.IngredientDTO, error) {
	if ingredientDTO.ID != uuid.Nil {
		return m.IngredientDTO{}, nil, errors.New("existing id on new element is not allowed")
	}

	if ingredientDTO.Name == "" {
		return m.IngredientDTO{}, nil, errors.New("name is empty")
	}
	if err := checkFactors(ingredientDTO); err != nil {
		return m.IngredientDTO{}, nil, err
	}

	exact, err := s.repo.FindByNormalizedName(ingredientDTO.Name)
	if err != nil {
		return m.IngredientDTO{}, nil, errors.New("internal server error")
	}
	if exact.ID != uuid.Nil {
		return m.IngredientDTO{}, []m.IngredientDTO{exact.ConvertToDTO()}, errors.New("duplicate")
	}

	if !force {
		similar, err := s.repo.FindSimilar(ingredientDTO.Name, similarityCandidateLimit)
		if err != nil {
			return m.IngredientDTO{}, nil, errors.New("internal server error")
		}
		if len(similar) > 0 {
			return m.IngredientDTO{}, m.Ingredient{}.ConvertAllToDTO(similar), errors.New("similar ingredients exist")
		}
	}

	ingredient := ingredientDTO.ConvertFromDTO()
	ingredient.CreatedBy = createdBy

	created, err := s.repo.Create(ingredient)
	if err != nil {
		if err.Error() == "duplicate" {
			return m.IngredientDTO{}, nil, err
		}
		return m.IngredientDTO{}, nil, errors.New("internal server error")
	}

	return created.ConvertToDTO(), nil, nil
}

// checkFactors returns invalid.Error when the density or grams per piece is
// not above 0 or does not fit its column. It looks at the value as the
// database rounds it: 0.00001 would be stored as the 0 that Convert cannot
// divide by.
func checkFactors(ingredientDTO m.IngredientDTO) error {
	for _, factor := range []*decimal.Decimal{ingredientDTO.DensityGPerMl, ingredientDTO.GramsPerPiece} {
		if factor == nil {
			continue
		}
		stored := factor.Round(factorDecimals)
		if !stored.IsPositive() || stored.GreaterThanOrEqual(maxFactor) {
			return invalid.Error("density and grams per piece must be above 0 and below 1000000")
		}
	}

	return nil
}

// Suggest returns the ingredients that best match q, for a type-ahead
// "pick an existing ingredient" UI.
func (s IngredientService) Suggest(q string) ([]m.IngredientDTO, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, errors.New("query is required")
	}

	found, err := s.repo.FindSuggestions(q, suggestionLimit)
	if err != nil {
		return nil, errors.New("internal server error")
	}
	if len(found) == 0 {
		return []m.IngredientDTO{}, nil // an empty JSON array instead of null
	}

	return m.Ingredient{}.ConvertAllToDTO(found), nil
}

// Update replaces the name, density and grams per piece of an ingredient on
// behalf of user by. A
// density or weight that is left out is cleared. It returns invalid.Error for
// values that cannot be stored and "duplicate" when the name is taken.
func (s IngredientService) Update(ingredientDTO m.IngredientDTO, by uuid.UUID) (m.IngredientDTO, error) {
	existing, err := s.repo.FindSingle(ingredientDTO.ConvertFromDTO())
	if err != nil {
		if err.Error() == "not found" {
			return m.IngredientDTO{}, err
		}
		return m.IngredientDTO{}, errors.New("internal server error")
	}

	name := strings.TrimSpace(ingredientDTO.Name)
	if name == "" {
		return m.IngredientDTO{}, invalid.Error("name is empty")
	}
	if err := checkFactors(ingredientDTO); err != nil {
		return m.IngredientDTO{}, err
	}

	existing.Name = name
	existing.DensityGPerMl = ingredientDTO.DensityGPerMl
	existing.GramsPerPiece = ingredientDTO.GramsPerPiece

	updated, err := s.repo.Update(existing, by)
	if err != nil {
		if err.Error() == "duplicate" {
			return m.IngredientDTO{}, err
		}
		return m.IngredientDTO{}, errors.New("internal server error")
	}

	return updated.ConvertToDTO(), nil
}

// Delete removes an ingredient from the catalog on behalf of user by. It returns *inuse.Error
// (mapped to 409 by the handler) when any recipe still uses it.
//
// The usage check and the delete are not one transaction, so an amount
// created in between can still slip through; the window is tiny and the
// effect (an amount pointing at a removed ingredient) is no worse than
// before this check existed.
func (s IngredientService) Delete(ingredientDTO m.IngredientDTO, by uuid.UUID) error {

	_, err := s.FindSingle(ingredientDTO)
	if err != nil {
		return errors.New("ingredient does not exist. nothing to delete")
	}

	count, err := s.usage.CountRecipesUsingIngredient(ingredientDTO.ID)
	if err != nil {
		return errors.New("internal server error")
	}
	if count > 0 {
		return &inuse.Error{Entity: "ingredient", RecipeCount: count}
	}

	err = s.repo.Delete(ingredientDTO.ConvertFromDTO(), by)
	if err != nil {
		return err
	}

	return nil
}

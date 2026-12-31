package repositories

import (
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pgUniqueViolation is Postgres's SQLSTATE for a unique constraint
// violation, used to recognize a race on the normalized_name unique
// index as a duplicate rather than a generic DB error.
const pgUniqueViolation = "23505"

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

type IngredientRepository struct {
	db *gorm.DB
}

func NewIngredientRepository(db *gorm.DB) *IngredientRepository {
	return &IngredientRepository{
		db: db,
	}
}

// likeEscaper makes a search text match literally inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// containing narrows a query to names that contain an already normalized text.
func containing(normalized string) string {
	return "%" + likeEscaper.Replace(normalized) + "%"
}

// matching returns a scope that narrows a query to the names that contain query,
// whatever the case and accents. An empty query matches everything.
func (r IngredientRepository) matching(query string) (func(*gorm.DB) *gorm.DB, error) {
	if query == "" {
		return func(db *gorm.DB) *gorm.DB { return db }, nil
	}
	normalized, err := r.normalize(query)
	if err != nil {
		return nil, err
	}
	return func(db *gorm.DB) *gorm.DB {
		return db.Where("normalized_name LIKE ?", containing(normalized))
	}, nil
}

// FindAll returns a page of the catalog by name. A query narrows it to the
// names that contain it.
func (r IngredientRepository) FindAll(pagination m.PaginationRequest, query string) ([]m.Ingredient, int64, error) {
	var ingredients []m.Ingredient
	var total int64

	matching, err := r.matching(query)
	if err != nil {
		return nil, 0, err
	}

	if err := r.db.Model(&m.Ingredient{}).Scopes(matching).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Without a fixed order, pages could overlap.
	if err := r.db.Scopes(matching).Order("normalized_name").Limit(pagination.Limit).Offset(pagination.Offset()).Find(&ingredients).Error; err != nil {
		return nil, 0, err
	}

	return ingredients, total, nil
}

// joinGaps joins every ingredient to the number of recipes that need a value it
// does not have: a density for an amount by volume, a weight for one by piece.
// Trashed recipes count too, because they can be restored.
//
// Ingredient IDs in amounts are text or uuid, depending on the age of the
// database. Hence the casts on both sides.
const joinGaps = `JOIN (
	SELECT gap.id, count(DISTINCT amounts.recipe_id) AS missing_in_recipes
	FROM amounts
	JOIN units ON units.id = amounts.unit_id
	JOIN ingredients gap ON gap.id::text = amounts.ingredient_id::text
	WHERE (units.dimension = ? AND gap.density_g_per_ml IS NULL)
	   OR (units.dimension = ? AND gap.grams_per_piece IS NULL)
	GROUP BY gap.id
) gaps ON gaps.id = ingredients.id`

// joinUnknownAllergens joins the ingredients with at least one unknown allergen
// to the number of recipes that use them, which can be 0.
const joinUnknownAllergens = `JOIN (
	SELECT gap.id, count(DISTINCT amounts.recipe_id) AS missing_in_recipes
	FROM ingredients gap
	LEFT JOIN amounts ON gap.id::text = amounts.ingredient_id::text
	WHERE ? > (SELECT count(*) FROM ingredient_allergens known WHERE known.ingredient_id = gap.id)
	GROUP BY gap.id
) gaps ON gaps.id = ingredients.id`

// FindGaps is FindAll for only the ingredients without a density or weight that
// recipes need. Those that affect the most recipes come first.
func (r IngredientRepository) FindGaps(pagination m.PaginationRequest, query string) ([]m.IngredientGap, int64, error) {
	return r.findGaps(pagination, query, joinGaps, m.DimensionVolume, m.DimensionCount)
}

// FindUnknownAllergens is FindAll for only the ingredients with an unknown
// allergen. Those that the most recipes use come first.
func (r IngredientRepository) FindUnknownAllergens(pagination m.PaginationRequest, query string) ([]m.IngredientGap, int64, error) {
	return r.findGaps(pagination, query, joinUnknownAllergens, len(m.Allergens))
}

// findGaps pages through the ingredients that join, with its args, keeps. It
// has to join them to gaps.missing_in_recipes.
func (r IngredientRepository) findGaps(pagination m.PaginationRequest, query, join string, args ...any) ([]m.IngredientGap, int64, error) {
	var gaps []m.IngredientGap
	var total int64

	matching, err := r.matching(query)
	if err != nil {
		return nil, 0, err
	}
	withGaps := func(db *gorm.DB) *gorm.DB {
		return db.Model(&m.Ingredient{}).Joins(join, args...)
	}

	if err := r.db.Scopes(withGaps, matching).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := r.db.Scopes(withGaps, matching).Select("ingredients.*, gaps.missing_in_recipes").
		Order("gaps.missing_in_recipes DESC, normalized_name").
		Limit(pagination.Limit).Offset(pagination.Offset()).Find(&gaps).Error; err != nil {
		return nil, 0, err
	}

	return gaps, total, nil
}

// FindByIDs returns the ingredients with the given IDs, in no particular order.
// Unknown IDs are left out.
func (r IngredientRepository) FindByIDs(ids []uuid.UUID) ([]m.Ingredient, error) {
	var ingredients []m.Ingredient
	err := r.db.Where("id IN ?", ids).Find(&ingredients).Error
	return ingredients, err
}

func (r IngredientRepository) FindSingle(ingredient m.Ingredient) (m.Ingredient, error) {

	result := r.db.First(&ingredient)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return m.Ingredient{}, errors.New("not found")
		} else {
			return m.Ingredient{}, result.Error
		}
	}

	return ingredient, nil
}

func (r IngredientRepository) FindByName(name string) (m.Ingredient, error) {
	var ing m.Ingredient
	err := r.db.
		Where("name = ?", name).
		First(&ing).
		Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Not found is signaled by a zero value + nil error, not an error.
			return m.Ingredient{}, nil
		}
		return m.Ingredient{}, err
	}

	return ing, nil
}

// normalize computes name's normalized form the same way Postgres's
// normalized_name generated column does, so the result can be compared
// against that column with a plain `=`.
func (r IngredientRepository) normalize(name string) (string, error) {
	var normalized string
	err := r.db.Raw(
		`SELECT lower(immutable_unaccent(trim(regexp_replace(?, '\s+', ' ', 'g'))))`,
		name,
	).Scan(&normalized).Error
	return normalized, err
}

// FindByNormalizedName looks up an ingredient whose normalized_name
// exactly matches name's normalized form (so "Tomaat " matches an
// existing "tomaat"). Mirrors FindByName's not-found-is-empty-not-error convention.
func (r IngredientRepository) FindByNormalizedName(name string) (m.Ingredient, error) {
	normalized, err := r.normalize(name)
	if err != nil {
		return m.Ingredient{}, err
	}

	var ing m.Ingredient
	err = r.db.Where("normalized_name = ?", normalized).First(&ing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return m.Ingredient{}, nil
		}
		return m.Ingredient{}, err
	}

	return ing, nil
}

// FindSimilar returns up to limit ingredients whose normalized_name is
// at least 0.6 similar (pg_trgm) to name's normalized form, most similar first.
func (r IngredientRepository) FindSimilar(name string, limit int) ([]m.Ingredient, error) {
	normalized, err := r.normalize(name)
	if err != nil {
		return nil, err
	}

	var ings []m.Ingredient
	err = r.db.
		Where("similarity(normalized_name, ?) > 0.6", normalized).
		Clauses(clause.OrderBy{
			Expression: clause.Expr{SQL: "similarity(normalized_name, ?) DESC", Vars: []interface{}{normalized}},
		}).
		Limit(limit).
		Find(&ings).Error
	if err != nil {
		return nil, err
	}

	return ings, nil
}

// FindSuggestions returns up to limit ingredients for a name that is still
// being typed: names that start with it, then names that contain it or
// resemble it (pg_trgm), so that a typo still finds something.
func (r IngredientRepository) FindSuggestions(name string, limit int) ([]m.Ingredient, error) {
	normalized, err := r.normalize(name)
	if err != nil {
		return nil, err
	}

	var ings []m.Ingredient
	err = r.db.
		Where("normalized_name LIKE ? OR similarity(normalized_name, ?) > 0.3", containing(normalized), normalized).
		Clauses(clause.OrderBy{
			Expression: clause.Expr{
				SQL:  "starts_with(normalized_name, ?) DESC, similarity(normalized_name, ?) DESC, normalized_name",
				Vars: []interface{}{normalized, normalized},
			},
		}).
		Limit(limit).
		Find(&ings).Error
	return ings, err
}

// freeName lets name be used again after the ingredient that had it was
// deleted. The unique indexes also cover deleted rows, and no recipe can
// refer to one: an ingredient in use cannot be deleted.
func (r IngredientRepository) freeName(tx *gorm.DB, name string) error {
	normalized, err := r.normalize(name)
	if err != nil {
		return err
	}
	return tx.Unscoped().
		Where("deleted_at IS NOT NULL AND normalized_name = ?", normalized).
		Delete(&m.Ingredient{}).Error
}

// subject describes ingredient for the change log.
func subject(ingredient m.Ingredient) changelog.Subject {
	return changelog.Subject{
		Kind: changelog.KindIngredient,
		ID:   ingredient.ID,
		Name: ingredient.Name,
		Values: []changelog.Value{
			{Field: "density_g_per_ml", Text: factorText(ingredient.DensityGPerMl)},
			{Field: "grams_per_piece", Text: factorText(ingredient.GramsPerPiece)},
		},
	}
}

// factorText returns factor as its numeric(10,4) column stores it.
func factorText(factor *decimal.Decimal) string {
	if factor == nil {
		return ""
	}
	return factor.Round(4).String()
}

// Create inserts ingredient, created by ingredient.CreatedBy. A
// unique_violation on normalized_name (the caller's own FindByNormalizedName
// check having raced with a near-simultaneous create) is reported as a
// "duplicate" sentinel rather than a raw DB error.
func (r IngredientRepository) Create(ingredient m.Ingredient) (m.Ingredient, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := r.freeName(tx, ingredient.Name); err != nil {
			return err
		}
		if err := tx.Create(&ingredient).Error; err != nil {
			return err
		}
		return changelog.RecordCreate(tx, ingredient.CreatedBy, subject(ingredient))
	})
	return ingredient, saveError(err)
}

// Update stores the name, density and weight per piece on behalf of user by,
// also when one of the last two was cleared. A name that is taken is reported as
// "duplicate".
func (r IngredientRepository) Update(ingredient m.Ingredient, by uuid.UUID) (m.Ingredient, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lock(tx, ingredient.ID)
		if err != nil {
			return err
		}
		if err := r.freeName(tx, ingredient.Name); err != nil {
			return err
		}
		if err := tx.Model(&ingredient).Select("Name", "DensityGPerMl", "GramsPerPiece").Updates(&ingredient).Error; err != nil {
			return err
		}
		return changelog.RecordUpdate(tx, by, subject(existing), subject(ingredient))
	})
	return ingredient, saveError(err)
}

func saveError(err error) error {
	if isUniqueViolation(err) {
		return errors.New("duplicate")
	}
	return err
}

// Delete removes ingredient on behalf of user by.
func (r IngredientRepository) Delete(ingredient m.Ingredient, by uuid.UUID) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lock(tx, ingredient.ID)
		if err != nil {
			return err
		}
		if err := tx.Delete(&existing).Error; err != nil {
			return err
		}
		return changelog.RecordDelete(tx, by, subject(existing))
	})
}

// lock returns the ingredient with id and keeps others from changing it until
// the end of tx.
func lock(tx *gorm.DB, id uuid.UUID) (m.Ingredient, error) {
	var ingredient m.Ingredient
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&ingredient, "id = ?", id).Error
	return ingredient, err
}

package repositories

import (
	"errors"
	"strings"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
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

// FindAll returns a page of the catalog by name. A query narrows it to the
// names that contain it, whatever the case and accents.
func (r IngredientRepository) FindAll(pagination m.PaginationRequest, query string) ([]m.Ingredient, int64, error) {
	var ingredients []m.Ingredient
	var total int64

	matching := func(db *gorm.DB) *gorm.DB { return db }
	if query != "" {
		normalized, err := r.normalize(query)
		if err != nil {
			return nil, 0, err
		}
		matching = func(db *gorm.DB) *gorm.DB {
			return db.Where("normalized_name LIKE ?", containing(normalized))
		}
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

// Create inserts ingredient. A unique_violation on normalized_name
// (the caller's own FindByNormalizedName check having raced with a
// near-simultaneous create) is reported as a "duplicate" sentinel
// rather than a raw DB error.
func (r IngredientRepository) Create(ingredient m.Ingredient) (m.Ingredient, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := r.freeName(tx, ingredient.Name); err != nil {
			return err
		}

		if err := tx.Create(&ingredient).Error; err != nil {
			if isUniqueViolation(err) {
				return errors.New("duplicate")
			}
			return err
		}

		return nil
	}); err != nil {
		return ingredient, err
	}

	return ingredient, nil
}

// Update stores the name, density and weight per piece, also when one of the
// last two was cleared. A name that is taken is reported as "duplicate".
func (r IngredientRepository) Update(ingredient m.Ingredient) (m.Ingredient, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := r.freeName(tx, ingredient.Name); err != nil {
			return err
		}

		if err := tx.Model(&ingredient).Select("Name", "DensityGPerMl", "GramsPerPiece").Updates(&ingredient).Error; err != nil {
			if isUniqueViolation(err) {
				return errors.New("duplicate")
			}
			return err
		}

		return nil
	}); err != nil {
		return ingredient, err
	}

	return ingredient, nil
}

func (r IngredientRepository) Delete(ingredient m.Ingredient) error {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Delete(&ingredient).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	return nil
}

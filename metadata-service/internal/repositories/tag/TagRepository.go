package repositories

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// pgUniqueViolation is Postgres's SQLSTATE for a unique constraint violation.
const pgUniqueViolation = "23505"

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

type TagRepository struct {
	db *gorm.DB
}

func NewTagRepository(db *gorm.DB) *TagRepository {
	return &TagRepository{
		db: db,
	}
}

// FindAll returns a page of the tags by name, and how many there are.
func (r *TagRepository) FindAll(pagination m.PaginationRequest) ([]m.Tag, int64, error) {
	var tags []m.Tag
	var total int64

	if err := r.db.Model(&m.Tag{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Without a fixed order, pages could overlap.
	if err := r.db.Order("normalized_name").Limit(pagination.Limit).Offset(pagination.Offset()).Find(&tags).Error; err != nil {
		return nil, 0, err
	}

	return tags, total, nil
}

func (r *TagRepository) FindSingle(tag m.Tag) (m.Tag, error) {

	result := r.db.First(&tag)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return m.Tag{}, errors.New("not found")
		} else {
			return m.Tag{}, result.Error
		}
	}

	return tag, nil
}

// CountRecipes returns how many recipes use each of the given tags, whoever may
// read them. Trashed recipes count too: a restored one has its tags back. Unused
// tags are left out.
func (r *TagRepository) CountRecipes(ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	var rows []struct {
		TagID uuid.UUID
		Count int64
	}
	if err := r.db.Table("recipe_tags").
		Select("tag_id, count(*) AS count").
		Where("tag_id IN ?", ids).
		Group("tag_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	counts := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		counts[row.TagID] = row.Count
	}
	return counts, nil
}

// FindByName returns the tag whose name equals name apart from case, accents
// and whitespace, or "not found".
func (r *TagRepository) FindByName(name string) (m.Tag, error) {
	var tag m.Tag
	err := r.db.Where("normalized_name = "+fmt.Sprintf(normalizedName, "?::text"), name).First(&tag).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m.Tag{}, errors.New("not found")
	}
	return tag, err
}

// freeName lets name be used again after the tag that had it was deleted. The
// unique indexes also cover deleted rows. A tag can be deleted while in use, so
// its links go too.
func freeName(tx *gorm.DB, name string) error {
	var ids []uuid.UUID
	if err := tx.Unscoped().Model(&m.Tag{}).
		Where("deleted_at IS NOT NULL AND normalized_name = "+fmt.Sprintf(normalizedName, "?::text"), name).
		Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	if err := tx.Exec("DELETE FROM recipe_tags WHERE tag_id IN ?", ids).Error; err != nil {
		return err
	}
	return tx.Unscoped().Where("id IN ?", ids).Delete(&m.Tag{}).Error
}

// Create stores a new tag. A name that is taken is reported as "duplicate".
func (r *TagRepository) Create(tag m.Tag) (m.Tag, error) {
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := freeName(tx, tag.Name); err != nil {
			return err
		}
		return tx.Create(&tag).Error
	}); err != nil {
		if isUniqueViolation(err) {
			return m.Tag{}, errors.New("duplicate")
		}
		return m.Tag{}, err
	}

	return tag, nil
}

// Update renames a tag. A name that another tag has is reported as "duplicate",
// and a tag that does not exist as "not found".
func (r *TagRepository) Update(tag m.Tag) (m.Tag, error) {
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := freeName(tx, tag.Name); err != nil {
			return err
		}
		result := tx.Updates(&tag)
		if result.Error == nil && result.RowsAffected == 0 {
			return errors.New("not found")
		}
		return result.Error
	}); err != nil {
		if isUniqueViolation(err) {
			return m.Tag{}, errors.New("duplicate")
		}
		return m.Tag{}, err
	}

	return tag, nil
}

func (r *TagRepository) Delete(tag m.Tag) error {
	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Delete(&tag).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	return nil
}

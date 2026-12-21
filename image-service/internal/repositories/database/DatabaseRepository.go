package repositories

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
)

type DatabaseRepository struct {
	db *gorm.DB
}

func NewDatabaseRepository(db *gorm.DB) *DatabaseRepository {
	return &DatabaseRepository{
		db: db,
	}
}

func (r DatabaseRepository) FindAll(pagination m.PaginationRequest) ([]m.ImageData, int64, error) {
	var images []m.ImageData
	var total int64

	if err := r.db.Model(&m.ImageData{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := r.db.
		Limit(pagination.Limit).
		Offset(pagination.Offset()).
		Find(&images).Error; err != nil {
		return nil, 0, err
	}

	return images, total, nil
}

// FindByEntities returns every image of the given entities, oldest first.
func (r DatabaseRepository) FindByEntities(entityType string, entityIDs []uuid.UUID) ([]m.ImageData, error) {
	var images []m.ImageData
	err := r.db.
		Where("entity_type = ? AND entity_id IN ?", entityType, entityIDs).
		Order("id").
		Find(&images).Error
	return images, err
}

// Find returns the oldest image matching every ID, EntityType and EntityID
// set on filter. A filter with neither an ID nor an EntityID finds nothing.
func (r DatabaseRepository) Find(filter m.ImageData) (m.ImageData, error) {
	if filter.ID == uuid.Nil && filter.EntityID == uuid.Nil {
		return m.ImageData{}, errors.New("not found")
	}

	// First(&filter) would only use the primary key and ignore the entity.
	var image m.ImageData
	result := r.db.
		Where(&m.ImageData{ID: filter.ID, EntityType: filter.EntityType, EntityID: filter.EntityID}).
		First(&image)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return m.ImageData{}, errors.New("not found")
		} else {
			return m.ImageData{}, result.Error
		}
	}

	return image, nil
}

func (r DatabaseRepository) Create(image m.ImageData) (m.ImageData, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Create(&image).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return m.ImageData{}, err
	}

	return image, nil
}

func (r DatabaseRepository) Update(image m.ImageData) (m.ImageData, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Updates(&image).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return m.ImageData{}, err
	}

	return image, nil

}

func (r DatabaseRepository) Delete(image m.ImageData) error {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Delete(&image).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	return nil
}

// PurgeEntity hard-deletes every image attached to (entityType, entityID)
// inside tx, soft-deleted ones included. deleteObject removes each image's
// stored file and runs before the rows go: if it fails, the error rolls tx
// back so the rows stay and a retry finds them again. deleteObject must
// treat an object that is already gone as success.
func (r DatabaseRepository) PurgeEntity(tx *gorm.DB, entityType string, entityID uuid.UUID, deleteObject func(m.ImageData) error) error {
	var images []m.ImageData
	if err := tx.Unscoped().
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Find(&images).Error; err != nil {
		return err
	}
	if len(images) == 0 {
		return nil
	}

	for _, image := range images {
		if err := deleteObject(image); err != nil {
			return fmt.Errorf("delete stored file of image %s: %w", image.ID, err)
		}
	}

	return tx.Unscoped().
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Delete(&m.ImageData{}).Error
}

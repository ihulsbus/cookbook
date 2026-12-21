package repositories

import (
	"errors"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"

	"gorm.io/gorm"
)

// entityTypeRecipe matches the EntityType InstructionService stamps on
// every instruction it creates.
const entityTypeRecipe = "recipe"

type InstructionRepository struct {
	db *gorm.DB
}

func NewInstructionRepository(db *gorm.DB) *InstructionRepository {
	return &InstructionRepository{
		db: db,
	}
}

func (r InstructionRepository) Find(entityID uuid.UUID) (*[]m.Instruction, error) {
	var instruction []m.Instruction

	result := r.db.Order("sequence").Find(&instruction, "entity_id = ?", entityID)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, errors.New("not found")
		} else {
			return nil, result.Error
		}
	}

	if len(instruction) == 0 {
		// GORM doesn't return ErrRecordNotFound for an empty slice result
		return nil, errors.New("not found")
	}

	return &instruction, nil
}

func (r InstructionRepository) Create(instruction *[]m.Instruction) (*[]m.Instruction, error) {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Create(instruction).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return nil, err
	}

	return instruction, nil
}

// Replace makes instructions the complete set for entityID, whatever was there
// before, in one transaction. An empty set just clears the entity.
func (r InstructionRepository) Replace(entityID uuid.UUID, instructions []m.Instruction) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("entity_id = ?", entityID).Delete(&m.Instruction{}).Error; err != nil {
			return err
		}
		if len(instructions) == 0 {
			return nil // GORM rejects inserting an empty slice
		}
		return tx.Create(&instructions).Error
	})
}

func (r InstructionRepository) Delete(instruction *[]m.Instruction) error {

	if err := r.db.Transaction(func(tx *gorm.DB) error {

		if err := tx.Delete(&instruction).Error; err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	return nil
}

// PurgeRecipe hard-deletes every instruction of recipeID inside tx,
// including ones already soft-deleted. It is the instruction-service's
// authz.PurgeHook for recipe.purged; repeat calls are a no-op.
func (r InstructionRepository) PurgeRecipe(tx *gorm.DB, recipeID uuid.UUID) error {
	return tx.Unscoped().
		Where("entity_type = ? AND entity_id = ?", entityTypeRecipe, recipeID).
		Delete(&m.Instruction{}).Error
}

package repositories

import (
	"errors"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pgUniqueViolation is Postgres's SQLSTATE for a unique constraint violation.
const pgUniqueViolation = "23505"

type UnitRepository struct {
	db *gorm.DB
}

func NewUnitRepository(db *gorm.DB) *UnitRepository {
	return &UnitRepository{
		db: db,
	}
}

func (r UnitRepository) FindAll(pagination m.PaginationRequest) ([]m.Unit, int64, error) {
	var units []m.Unit
	var total int64

	if err := r.db.Model(&m.Unit{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := r.db.Order("full_name").Limit(pagination.Limit).Offset(pagination.Offset()).Find(&units).Error; err != nil {
		return nil, 0, err
	}

	return units, total, nil
}

// FindByIDs returns the units with the given IDs, in no particular order.
// Unknown IDs are left out.
func (r UnitRepository) FindByIDs(ids []uuid.UUID) ([]m.Unit, error) {
	var units []m.Unit
	err := r.db.Where("id IN ?", ids).Find(&units).Error
	return units, err
}

func (r UnitRepository) FindSingle(unit m.Unit) (m.Unit, error) {
	var result *gorm.DB

	if unit.ID == uuid.Nil {
		result = r.db.First(&unit, "full_name = ?", unit.FullName)
	} else {
		result = r.db.First(&unit)
	}
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return m.Unit{}, errors.New("not found")
		} else {
			return m.Unit{}, result.Error
		}
	}

	return unit, nil
}

// subject describes unit for the change log.
func subject(unit m.Unit) changelog.Subject {
	return changelog.Subject{
		Kind: changelog.KindUnit,
		ID:   unit.ID,
		Name: unit.FullName,
		Values: []changelog.Value{
			{Field: "short_name", Text: unit.ShortName},
			{Field: "dimension", Text: string(unit.Dimension)},
			// As the numeric(16,6) column stores it.
			{Field: "to_base", Text: unit.ToBase.Round(6).String()},
		},
	}
}

// Create stores a new unit on behalf of user by.
func (r UnitRepository) Create(unit m.Unit, by uuid.UUID) (m.Unit, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&unit).Error; err != nil {
			return err
		}
		return changelog.RecordCreate(tx, by, subject(unit))
	})
	return unit, err
}

// CreateDefaults adds those of units whose name and abbreviation are both free.
func (r UnitRepository) CreateDefaults(units []m.Unit) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		for _, unit := range units {
			added := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&unit)
			if added.Error != nil {
				return added.Error
			}
			if added.RowsAffected == 0 {
				continue
			}
			if err := changelog.RecordCreate(tx, changelog.System, subject(unit)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Update stores every field of unit on behalf of user by. A name or
// abbreviation that is taken is reported as "duplicate".
func (r UnitRepository) Update(unit m.Unit, by uuid.UUID) (m.Unit, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lock(tx, unit.ID)
		if err != nil {
			return err
		}
		if err := tx.Model(&unit).Select("FullName", "ShortName", "Dimension", "ToBase").Updates(&unit).Error; err != nil {
			return err
		}
		return changelog.RecordUpdate(tx, by, subject(existing), subject(unit))
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		err = errors.New("duplicate")
	}
	return unit, err
}

// Delete removes unit on behalf of user by.
func (r UnitRepository) Delete(unit m.Unit, by uuid.UUID) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lock(tx, unit.ID)
		if err != nil {
			return err
		}
		if err := tx.Delete(&existing).Error; err != nil {
			return err
		}
		return changelog.RecordDelete(tx, by, subject(existing))
	})
}

// lock returns the unit with id and keeps others from changing it until the end
// of tx.
func lock(tx *gorm.DB, id uuid.UUID) (m.Unit, error) {
	var unit m.Unit
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&unit, "id = ?", id).Error
	return unit, err
}

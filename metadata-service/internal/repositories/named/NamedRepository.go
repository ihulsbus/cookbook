package repositories

import (
	"errors"
	"fmt"

	"metadata-service/internal/named"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pgUniqueViolation is Postgres's SQLSTATE for a unique constraint violation.
const pgUniqueViolation = "23505"

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

// normalizedName is the form in which names are compared: lowercase, without
// accents, and with whitespace trimmed and collapsed. %s is the name.
const normalizedName = `lower(immutable_unaccent(trim(regexp_replace(%s, '\s+', ' ', 'g'))))`

// hasName matches the rows whose name equals its parameter once normalized.
var hasName = "normalized_name = " + fmt.Sprintf(normalizedName, "?::text")

// NamedRepository stores the entries of one kind. Every change is logged in the
// same transaction; by is the user who made it.
type NamedRepository struct {
	db   *gorm.DB
	kind named.Kind
}

// NewNamedRepository builds a NamedRepository for kind. PreventDuplicates must
// have run for it.
func NewNamedRepository(db *gorm.DB, kind named.Kind) *NamedRepository {
	return &NamedRepository{db: db, kind: kind}
}

func (r *NamedRepository) table(db *gorm.DB) *gorm.DB { return db.Table(r.kind.Table) }

// FindAll returns a page of the entries by name, and how many there are.
func (r *NamedRepository) FindAll(pagination m.PaginationRequest) ([]named.Entry, int64, error) {
	var entries []named.Entry
	var total int64

	if err := r.table(r.db).Model(&named.Entry{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Without a fixed order, pages could overlap.
	if err := r.table(r.db).Order("normalized_name").Limit(pagination.Limit).Offset(pagination.Offset()).Find(&entries).Error; err != nil {
		return nil, 0, err
	}

	return entries, total, nil
}

// FindSingle returns the entry with id, or named.ErrNotFound.
func (r *NamedRepository) FindSingle(id uuid.UUID) (named.Entry, error) {
	return first(r.table(r.db).Where("id = ?", id))
}

// FindByName returns the entry whose name equals name apart from case, accents
// and whitespace, or named.ErrNotFound.
func (r *NamedRepository) FindByName(name string) (named.Entry, error) {
	return first(r.table(r.db).Where(hasName, name))
}

func first(query *gorm.DB) (named.Entry, error) {
	var entry named.Entry
	err := query.Take(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return named.Entry{}, named.ErrNotFound
	}
	return entry, err
}

// CountRecipes returns how many recipes use each of the given entries, whoever
// may read them. Trashed recipes count too: a restored one has its tags back.
// Unused entries are left out.
func (r *NamedRepository) CountRecipes(ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	return countRecipes(r.db, r.kind, ids)
}

func countRecipes(db *gorm.DB, kind named.Kind, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	var rows []struct {
		ID    uuid.UUID
		Count int64
	}
	if err := db.Table(kind.LinkTable).
		Select(kind.LinkColumn+" AS id, count(*) AS count").
		Where(kind.LinkColumn+" IN ?", ids).
		Group(kind.LinkColumn).
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	counts := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		counts[row.ID] = row.Count
	}
	return counts, nil
}

// freeName lets name be used again after the entry that had it was deleted. The
// unique indexes also cover deleted rows, so such a row gets its ID as its name.
func (r *NamedRepository) freeName(tx *gorm.DB, name string) error {
	return r.table(tx).Unscoped().Where("deleted_at IS NOT NULL AND "+hasName, name).
		UpdateColumn("name", gorm.Expr("id::text")).Error
}

// lock returns the entry with id and keeps others from changing or linking to
// it until the end of tx.
func (r *NamedRepository) lock(tx *gorm.DB, id uuid.UUID) (named.Entry, error) {
	return first(r.table(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id))
}

// Create stores a new entry. It returns named.ErrDuplicate when name is taken.
func (r *NamedRepository) Create(name string, by uuid.UUID) (named.Entry, error) {
	entry := named.Entry{ID: m.NewID(), Name: name}
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := r.freeName(tx, name); err != nil {
			return err
		}
		if err := r.table(tx).Create(&entry).Error; err != nil {
			return err
		}
		return changelog.RecordCreate(tx, by, subject(r.kind, entry))
	})
	return result(entry, err)
}

// Rename gives the entry with id another name. It returns named.ErrDuplicate
// when another entry has that name, and named.ErrNotFound.
func (r *NamedRepository) Rename(id uuid.UUID, name string, by uuid.UUID) (named.Entry, error) {
	var renamed named.Entry
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := r.lock(tx, id)
		if err != nil {
			return err
		}
		if err := r.freeName(tx, name); err != nil {
			return err
		}
		renamed = existing
		renamed.Name = name
		if err := r.table(tx).Select("Name", "UpdatedAt").Updates(&renamed).Error; err != nil {
			return err
		}
		return changelog.RecordUpdate(tx, by, subject(r.kind, existing), subject(r.kind, renamed))
	})
	return result(renamed, err)
}

func result(entry named.Entry, err error) (named.Entry, error) {
	if isUniqueViolation(err) {
		err = named.ErrDuplicate
	}
	if err != nil {
		return named.Entry{}, err
	}
	return entry, nil
}

// Delete removes the entry with id, also from the recipes that use it. For a
// required kind it returns *named.InUseError instead when there are any. An
// entry that does not exist is named.ErrNotFound.
func (r *NamedRepository) Delete(id uuid.UUID, by uuid.UUID) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		entry, err := r.lock(tx, id)
		if err != nil {
			return err
		}
		if r.kind.Required {
			counts, err := countRecipes(tx, r.kind, []uuid.UUID{id})
			if err != nil {
				return err
			}
			if count := counts[id]; count > 0 {
				return &named.InUseError{Kind: r.kind, RecipeCount: count}
			}
		}
		if err := r.table(tx).Delete(&entry).Error; err != nil {
			return err
		}
		return changelog.RecordDelete(tx, by, subject(r.kind, entry))
	})
}

// Merge gives every recipe with the entry from the entry into instead, deletes
// from, and returns into. It returns named.ErrNotFound when either is missing.
func (r *NamedRepository) Merge(from, into uuid.UUID, by uuid.UUID) (named.Entry, error) {
	var kept named.Entry
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var entries []named.Entry
		// Always in the same order, so that two merges cannot block each other.
		if err := r.table(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", []uuid.UUID{from, into}).Order("id").Find(&entries).Error; err != nil {
			return err
		}
		if len(entries) != 2 {
			return named.ErrNotFound
		}
		old := entries[0]
		kept = entries[1]
		if kept.ID != into {
			old, kept = kept, old
		}

		if err := moveRecipes(tx, r.kind, from, into); err != nil {
			return err
		}
		if err := r.table(tx).Delete(&old).Error; err != nil {
			return err
		}
		return changelog.RecordMerge(tx, by, subject(r.kind, old), subject(r.kind, kept))
	})
	return result(kept, err)
}

// moveRecipes gives the recipes with from the entry into instead. A recipe that
// has both keeps one.
func moveRecipes(tx *gorm.DB, kind named.Kind, from, into uuid.UUID) error {
	if kind.Required {
		return tx.Exec(fmt.Sprintf(`UPDATE %s SET %[2]s = ? WHERE %[2]s = ?`, kind.LinkTable, kind.LinkColumn), into, from).Error
	}
	if err := tx.Exec(fmt.Sprintf(`
		INSERT INTO %s (recipe_metadata_recipe_id, %[2]s)
		SELECT recipe_metadata_recipe_id, ?::uuid FROM %[1]s WHERE %[2]s = ?
		ON CONFLICT DO NOTHING`, kind.LinkTable, kind.LinkColumn), into, from).Error; err != nil {
		return err
	}
	return tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, kind.LinkTable, kind.LinkColumn), from).Error
}

func subject(kind named.Kind, entry named.Entry) changelog.Subject {
	return changelog.Subject{Kind: changelog.Kind(kind.Name), ID: entry.ID, Name: entry.Name}
}

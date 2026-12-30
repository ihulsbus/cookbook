package repositories

import (
	"fmt"

	"metadata-service/internal/named"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PreventDuplicates makes the database refuse an entry of kind whose name
// differs from another only in case, accents or whitespace. Entries that already
// do are merged into the oldest one first. It needs the tables of AutoMigrate
// and the change log, and is safe to repeat on every startup. See
// ingredient-service for the same on ingredients.
func PreventDuplicates(db *gorm.DB, kind named.Kind) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := run(tx, []step{
			// A trusted extension, so the service's own role can create it.
			{"create unaccent extension", `CREATE EXTENSION IF NOT EXISTS unaccent`},
			// unaccent() is only STABLE, which a generated column refuses. The
			// schema is named because restoring a backup runs without a search_path.
			{"create immutable_unaccent function", `
				CREATE OR REPLACE FUNCTION immutable_unaccent(text) RETURNS text AS $$
					SELECT public.unaccent('public.unaccent', $1)
				$$ LANGUAGE sql IMMUTABLE PARALLEL SAFE`},
			// Keeps another replica from adding a duplicate before the index is there.
			{"lock " + kind.Table, fmt.Sprintf(`LOCK TABLE %s, %s IN SHARE ROW EXCLUSIVE MODE`, kind.Table, kind.LinkTable)},
			{"add normalized_name", fmt.Sprintf(`
				ALTER TABLE %s ADD COLUMN IF NOT EXISTS normalized_name text
				GENERATED ALWAYS AS (`, kind.Table) + fmt.Sprintf(normalizedName, "name") + `) STORED`},
			// Deleted entries go first: their recipes must not get the entry back.
			{"free the names of deleted entries", fmt.Sprintf(`
				UPDATE %[1]s SET name = id::text WHERE deleted_at IS NOT NULL AND normalized_name IN (
					SELECT normalized_name FROM %[1]s GROUP BY normalized_name HAVING count(*) > 1)`, kind.Table)},
		}); err != nil {
			return err
		}
		if err := mergeDuplicates(tx, kind); err != nil {
			return fmt.Errorf("merge duplicates: %w", err)
		}
		return run(tx, []step{
			{"create unique index", fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS %[1]s_normalized_name_key ON %[1]s (normalized_name)`, kind.Table)},
		})
	})
}

type step struct{ name, sql string }

func run(tx *gorm.DB, steps []step) error {
	for _, step := range steps {
		if err := tx.Exec(step.sql).Error; err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return nil
}

// mergeDuplicates merges every entry that has an older one with the same name
// into the oldest. It does so for good: the unique index has no room for a
// deleted row.
func mergeDuplicates(tx *gorm.DB, kind named.Kind) error {
	var duplicates []struct {
		ID, OldestID     uuid.UUID
		Name, OldestName string
	}
	if err := tx.Raw(fmt.Sprintf(`
		SELECT * FROM (
			SELECT id, name, first_value(id) OVER oldest AS oldest_id, first_value(name) OVER oldest AS oldest_name
			FROM %s WINDOW oldest AS (PARTITION BY normalized_name ORDER BY created_at, id)
		) named WHERE id <> oldest_id`, kind.Table)).Scan(&duplicates).Error; err != nil {
		return err
	}

	for _, duplicate := range duplicates {
		old := named.Entry{ID: duplicate.ID, Name: duplicate.Name}
		oldest := named.Entry{ID: duplicate.OldestID, Name: duplicate.OldestName}
		if err := moveRecipes(tx, kind, old.ID, oldest.ID); err != nil {
			return err
		}
		if err := tx.Table(kind.Table).Unscoped().Delete(&old).Error; err != nil {
			return err
		}
		if err := changelog.RecordMerge(tx, changelog.System, subject(kind, old), subject(kind, oldest)); err != nil {
			return err
		}
	}
	return nil
}

// SeededDefault remembers that a default was added once. It keeps a default that
// an admin renamed or deleted from coming back at the next start.
type SeededDefault struct {
	Kind string `gorm:"type:varchar(20);primaryKey"`
	Name string `gorm:"type:varchar(100);primaryKey"`
}

// SeedDefaults adds the defaults of kind that were never added before. It needs
// the table of SeededDefault, and PreventDuplicates to have run.
func SeedDefaults(db *gorm.DB, kind named.Kind, defaults []string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Replicas that start together take turns.
		if err := tx.Exec(`LOCK TABLE seeded_defaults IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
			return err
		}
		var seeded []string
		if err := tx.Model(&SeededDefault{}).Where("kind = ?", kind.Name).Pluck("name", &seeded).Error; err != nil {
			return err
		}
		done := make(map[string]bool, len(seeded))
		for _, name := range seeded {
			done[name] = true
		}

		// Before this was remembered, every start added all defaults. So when
		// there are entries, a default that is missing was renamed or deleted.
		var existing int64
		if len(seeded) == 0 {
			if err := tx.Table(kind.Table).Count(&existing).Error; err != nil {
				return err
			}
		}

		for _, name := range defaults {
			if done[name] {
				continue
			}
			if existing == 0 {
				if err := addDefault(tx, kind, name); err != nil {
					return err
				}
			}
			if err := tx.Create(&SeededDefault{Kind: kind.Name, Name: name}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// addDefault adds an entry, unless there is one with that name.
func addDefault(tx *gorm.DB, kind named.Kind, name string) error {
	entry := named.Entry{ID: m.NewID(), Name: name}
	added := tx.Table(kind.Table).Clauses(clause.OnConflict{DoNothing: true}).Create(&entry)
	if added.Error != nil || added.RowsAffected == 0 {
		return added.Error
	}
	return changelog.RecordCreate(tx, changelog.System, subject(kind, entry))
}

package repositories

import (
	"fmt"

	"gorm.io/gorm"
)

// normalizedName is the form in which names are compared: lowercase, without
// accents, and with whitespace trimmed and collapsed. %s is the name.
const normalizedName = `lower(immutable_unaccent(trim(regexp_replace(%s, '\s+', ' ', 'g'))))`

// PreventDuplicates makes the database refuse a tag whose name differs from
// another only in case, accents or whitespace. Tags that already do are merged
// into the oldest one first. It needs the tables of AutoMigrate, and is safe to
// repeat on every startup. See ingredient-service for the same on ingredients.
func PreventDuplicates(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, step := range []struct{ name, sql string }{
			// A trusted extension, so the service's own role can create it.
			{"create unaccent extension", `CREATE EXTENSION IF NOT EXISTS unaccent`},
			// unaccent() is only STABLE, which a generated column refuses. The
			// schema is named because restoring a backup runs without a search_path.
			{"create immutable_unaccent function", `
				CREATE OR REPLACE FUNCTION immutable_unaccent(text) RETURNS text AS $$
					SELECT public.unaccent('public.unaccent', $1)
				$$ LANGUAGE sql IMMUTABLE PARALLEL SAFE`},
			// Keeps another replica from adding a duplicate before the index is there.
			{"lock tags", `LOCK TABLE tags, recipe_tags IN SHARE ROW EXCLUSIVE MODE`},
			{"add normalized_name", `
				ALTER TABLE tags ADD COLUMN IF NOT EXISTS normalized_name text
				GENERATED ALWAYS AS (` + fmt.Sprintf(normalizedName, "name") + `) STORED`},

			// Deleted tags go first: their recipes must not get the tag back.
			{"unlink deleted duplicates", `DELETE FROM recipe_tags WHERE tag_id IN (` + deletedDuplicates + `)`},
			{"remove deleted duplicates", `DELETE FROM tags WHERE id IN (` + deletedDuplicates + `)`},

			{"move recipes to the oldest tag", `
				INSERT INTO recipe_tags (recipe_metadata_recipe_id, tag_id)
				SELECT link.recipe_metadata_recipe_id, duplicate.oldest_id
				FROM recipe_tags link JOIN (` + duplicates + `) duplicate ON duplicate.id = link.tag_id
				ON CONFLICT DO NOTHING`},
			{"unlink duplicates", `DELETE FROM recipe_tags WHERE tag_id IN (SELECT id FROM (` + duplicates + `) duplicate)`},
			{"remove duplicates", `DELETE FROM tags WHERE id IN (SELECT id FROM (` + duplicates + `) duplicate)`},

			{"create unique index", `CREATE UNIQUE INDEX IF NOT EXISTS tags_normalized_name_key ON tags (normalized_name)`},
		} {
			if err := tx.Exec(step.sql).Error; err != nil {
				return fmt.Errorf("%s: %w", step.name, err)
			}
		}
		return nil
	})
}

const (
	// deletedDuplicates selects the deleted tags that share their name.
	deletedDuplicates = `
		SELECT id FROM tags WHERE deleted_at IS NOT NULL AND normalized_name IN (
			SELECT normalized_name FROM tags GROUP BY normalized_name HAVING count(*) > 1)`

	// duplicates selects every tag that has an older one with the same name.
	duplicates = `
		SELECT id, oldest_id FROM (
			SELECT id, first_value(id) OVER (PARTITION BY normalized_name ORDER BY created_at, id) AS oldest_id FROM tags
		) named WHERE id <> oldest_id`
)

package repositories

import "gorm.io/gorm"

// MigrateSections prepares an amounts table from before recipes had sections:
// it adds the section to the table and to its primary key. AutoMigrate cannot
// do this, because it never changes a primary key and cannot add a required
// column to a table with rows.
//
// It must run before AutoMigrate, which creates the table on a new database.
// It is safe on every startup, also when several replicas start together. The
// column keeps its default, so that the previous version still works while it
// is being replaced.
func MigrateSections(db *gorm.DB) error {
	return db.Exec(`
		DO $$
		DECLARE old_key text;
		BEGIN
			SELECT conname INTO old_key FROM pg_constraint
			WHERE conrelid = to_regclass('amounts') AND contype = 'p' AND cardinality(conkey) = 2;

			IF old_key IS NOT NULL THEN
				ALTER TABLE amounts ADD COLUMN IF NOT EXISTS section text NOT NULL DEFAULT '';
				EXECUTE format('ALTER TABLE amounts DROP CONSTRAINT %I, ADD PRIMARY KEY (recipe_id, ingredient_id, section)', old_key);
			END IF;
		END $$
	`).Error
}

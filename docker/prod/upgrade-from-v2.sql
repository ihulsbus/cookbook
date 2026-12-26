-- Prepares the databases of the feature-V2-microservices images for the current
-- ones, which add columns that must have a value. The services do the rest when
-- they start. Safe to run again. See PRODUCTION.md.
--
--   psql -v owner=<uuid> -v users_password=<password> -f upgrade-from-v2.sql

\set ON_ERROR_STOP on

SELECT current_setting('server_version_num')::int < 180000 AS too_old \gset
\if :too_old
  \warn 'Postgres 18 or newer is required.'
  SELECT 1/0 AS postgres_is_too_old;
\endif

-- Fails here, before any change, if it is not a UUID.
SELECT :'owner'::uuid AS new_owner;

SELECT format('CREATE USER users WITH PASSWORD %L', :'users_password')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'users') \gexec
SELECT 'CREATE DATABASE users OWNER users'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'users') \gexec

\connect recipe
BEGIN;
ALTER TABLE recipes ADD COLUMN IF NOT EXISTS owner_id uuid;
UPDATE recipes SET owner_id = :'owner' WHERE owner_id IS NULL;
ALTER TABLE recipes ALTER COLUMN owner_id SET NOT NULL;
COMMIT;

\connect ingredient
BEGIN;
ALTER TABLE ingredients ADD COLUMN IF NOT EXISTS created_by uuid;
UPDATE ingredients SET created_by = :'owner' WHERE created_by IS NULL;
ALTER TABLE ingredients ALTER COLUMN created_by SET NOT NULL;

-- The new version treats names that differ only in case or spacing as the same.
DO $$
DECLARE names text;
BEGIN
  SELECT string_agg(spellings, '; ') INTO names FROM (
    SELECT string_agg(quote_literal(name), ' = ') AS spellings
    FROM ingredients
    GROUP BY lower(trim(regexp_replace(name, '\s+', ' ', 'g')))
    HAVING count(*) > 1
  ) duplicates;
  IF names IS NOT NULL THEN
    RAISE EXCEPTION 'Merge or rename these ingredients first: %', names;
  END IF;
END $$;

-- From DefaultUnits in shared/models/UnitModels.go.
ALTER TABLE units ADD COLUMN IF NOT EXISTS dimension varchar(10);
ALTER TABLE units ADD COLUMN IF NOT EXISTS to_base numeric(16,6);
UPDATE units SET dimension = known.dimension, to_base = known.to_base
FROM (VALUES
  ('tsp', 'volume', 4.92892),
  ('tbsp', 'volume', 14.7868),
  ('fl oz', 'volume', 29.5735),
  ('c', 'volume', 236.588),
  ('pt', 'volume', 473.176),
  ('qt', 'volume', 946.353),
  ('gal', 'volume', 3785.41),
  ('ml', 'volume', 1),
  ('dl', 'volume', 100),
  ('l', 'volume', 1000),
  ('pn', 'volume', 0.31),
  ('oz', 'mass', 28.3495),
  ('lb', 'mass', 453.592),
  ('mg', 'mass', 0.001),
  ('g', 'mass', 1),
  ('kg', 'mass', 1000),
  ('cloves', 'count', 1),
  ('pcs', 'count', 1)
) AS known (short_name, dimension, to_base)
WHERE units.short_name = known.short_name AND units.dimension IS NULL;

DO $$
DECLARE names text;
BEGIN
  SELECT string_agg(full_name, ', ') INTO names FROM units WHERE dimension IS NULL OR to_base IS NULL;
  IF names IS NOT NULL THEN
    RAISE EXCEPTION 'Add these units to the list in this script first: %', names;
  END IF;
END $$;
ALTER TABLE units ALTER COLUMN dimension SET NOT NULL, ALTER COLUMN to_base SET NOT NULL;
COMMIT;

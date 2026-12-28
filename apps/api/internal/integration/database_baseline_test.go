//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"heyblog-api/internal/infrastructure/database"
)

func TestBaselineRejectsUnmarkedDatabaseBeforeChangingHistory(t *testing.T) {
	fixture := newAuditMigrationFixture(t)
	ctx := t.Context()
	if _, err := fixture.admin.Exec(ctx, "CREATE SCHEMA identity AUTHORIZATION migrator"); err != nil {
		t.Fatal(err)
	}
	adminURL, err := fixture.container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	err = database.Migrate(ctx, databaseURLForRole(t, adminURL, "migrator", "migrator-secret"))
	if err == nil || !strings.Contains(err.Error(), "legacy database history requires rebuilding") {
		t.Fatalf("legacy migration error = %v", err)
	}
	var untouched bool
	if err := fixture.admin.QueryRow(ctx, `SELECT to_regclass('migration.baseline') IS NULL
		AND to_regclass('migration.goose_db_version') IS NULL`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("legacy metadata untouched = %v: %v", untouched, err)
	}
}

func TestBaselineResumesAfterInitializationFailure(t *testing.T) {
	fixture := newAuditMigrationFixture(t)
	ctx := t.Context()
	adminURL, err := fixture.container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	migrationURL := databaseURLForRole(t, adminURL, "migrator", "migrator-secret")
	if _, err := fixture.admin.Exec(ctx, "ALTER ROLE api_runtime RESET session_preload_libraries"); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, migrationURL); err == nil || !strings.Contains(err.Error(), "missing the AGE session preload") {
		t.Fatalf("initialization prerequisite error = %v", err)
	}
	if _, err := fixture.admin.Exec(ctx, "ALTER ROLE api_runtime SET session_preload_libraries = 'age'"); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, migrationURL); err != nil {
		t.Fatalf("resume marked baseline: %v", err)
	}
	if err := database.Migrate(ctx, migrationURL); err != nil {
		t.Fatalf("repeat marked baseline: %v", err)
	}
	// Verify the same logical seed across random UUIDs and the schema split.
	tx, err := fixture.admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
CREATE FUNCTION pg_temp.backup_seed_scrub(p_value jsonb, p_ids jsonb) RETURNS jsonb
    LANGUAGE plpgsql IMMUTABLE
    SET search_path TO 'pg_catalog'
    AS $$
DECLARE result jsonb; pair record;
BEGIN
 CASE jsonb_typeof(p_value)
 WHEN 'object' THEN
  result:='{}';
  FOR pair IN SELECT * FROM jsonb_each(p_value) LOOP
   IF pair.key NOT IN ('created_at','updated_at','archived_at') THEN result:=result||jsonb_build_object(pair.key,pg_temp.backup_seed_scrub(pair.value,p_ids)); END IF;
  END LOOP;
  RETURN result;
 WHEN 'array' THEN
  SELECT COALESCE(jsonb_agg(pg_temp.backup_seed_scrub(value,p_ids)),'[]') INTO result FROM jsonb_array_elements(p_value);
  RETURN result;
 WHEN 'string' THEN RETURN COALESCE(p_ids->(p_value#>>'{}'),p_value);
 ELSE RETURN p_value;
 END CASE;
END $$;
CREATE FUNCTION pg_temp.backup_seed_fingerprint() RETURNS text
    LANGUAGE plpgsql STABLE
    SET search_path TO 'pg_catalog'
    AS $_$
DECLARE ids jsonb; dataset text; records jsonb; result jsonb:='{}';
BEGIN
 SELECT COALESCE(jsonb_object_agg(id,label),'{}') INTO ids FROM (
  SELECT alias_id::text id,'alias:'||system_key label FROM taxonomy.tag_identity_aliases WHERE alias_kind='TAG' AND system_key IS NOT NULL
  UNION ALL SELECT t.id::text,'tag:'||t.normalized_name FROM taxonomy.tags t
  UNION ALL SELECT c.id::text,'cascade:'||c.scope||':'||c.taxonomy_key FROM taxonomy.tag_cascades c
  UNION ALL SELECT id::text,'component:'||normalized_name FROM taxonomy.software_components
 ) identities;
 FOREACH dataset IN ARRAY ARRAY['taxonomy.tags','taxonomy.tag_cascades','taxonomy.tag_identity_aliases','taxonomy.software_components'] LOOP
  EXECUTE format('SELECT COALESCE(jsonb_agg(row ORDER BY row::text),''[]''::jsonb) FROM (SELECT pg_temp.backup_seed_scrub(to_jsonb(t),$1) row FROM %s t) s',dataset) INTO records USING ids;
  result:=result||jsonb_build_object(replace(dataset,'taxonomy.','directory.'),records);
 END LOOP;
 RETURN md5(result::text);
END $_$;`); err != nil {
		t.Fatal(err)
	}
	var signature string
	if err := tx.QueryRow(ctx, "SELECT pg_temp.backup_seed_fingerprint()").Scan(&signature); err != nil || signature != "5f865e286d7181374a1d15c0efc64abc" {
		t.Fatalf("resumed seed signature = %q: %v", signature, err)
	}
}

func TestBaselineRejectsPreviousLineagesBeforeChangingHistory(t *testing.T) {
	for _, test := range []struct {
		identity string
		versions []int64
	}{
		{"heyblog-final-schema-3-2026-10", []int64{0, 1, 2, 3, 4, 5, 7, 9, 10, 11, 13, 21, 23, 26, 29}},
		{"heyblog-final-schema-3-2026-10-sequential", []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}},
	} {
		t.Run(test.identity, func(t *testing.T) {
			fixture := newAuditMigrationFixture(t)
			ctx := t.Context()
			if _, err := fixture.admin.Exec(ctx, `
		SET ROLE migrator;
		CREATE TABLE migration.baseline (
			singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
			identity text NOT NULL
		);
		CREATE TABLE migration.goose_db_version (
			id integer GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			version_id bigint NOT NULL,
			is_applied boolean NOT NULL,
			tstamp timestamp NOT NULL DEFAULT now()
		);
		RESET ROLE;
	`); err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.admin.Exec(ctx, "INSERT INTO migration.baseline(identity) VALUES ($1)", test.identity); err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.admin.Exec(ctx, `INSERT INTO migration.goose_db_version(version_id, is_applied)
		SELECT version, true FROM unnest($1::bigint[]) AS version`, test.versions); err != nil {
				t.Fatal(err)
			}
			const historyQuery = "SELECT jsonb_agg(to_jsonb(history) ORDER BY id)::text FROM migration.goose_db_version AS history"
			var before string
			if err := fixture.admin.QueryRow(ctx, historyQuery).Scan(&before); err != nil {
				t.Fatal(err)
			}
			adminURL, err := fixture.container.ConnectionString(ctx, "sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}

			err = database.Migrate(ctx, databaseURLForRole(t, adminURL, "migrator", "migrator-secret"))
			if err == nil || !strings.Contains(err.Error(), "unsupported database baseline") {
				t.Fatalf("previous lineage migration error = %v", err)
			}
			var after string
			if err := fixture.admin.QueryRow(ctx, historyQuery).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != before {
				t.Fatal("rejected baseline changed Goose history")
			}
			var identity string
			if err := fixture.admin.QueryRow(ctx, "SELECT identity FROM migration.baseline WHERE singleton").Scan(&identity); err != nil {
				t.Fatal(err)
			}
			if identity != test.identity {
				t.Fatalf("rejected baseline changed identity to %q", identity)
			}
		})
	}
}

package store

// The integration test needs a MySQL server. CI starts one, sets
// SKINS_TEST_DSN and SKINS_REQUIRE_DB=1, and the test then fails rather than
// skips if the DSN is missing: a green run without a database is exactly what
// this file exists to prevent.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nebula-client/installer/skins/internal/config"
)

// testConfig builds a configuration for the test database.
func testConfig(t *testing.T) config.Config {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("SKINS_TEST_DSN"))
	if dsn == "" {
		if strings.TrimSpace(os.Getenv("SKINS_REQUIRE_DB")) == "1" {
			t.Fatal("SKINS_REQUIRE_DB=1 but SKINS_TEST_DSN is empty: the integration test must run in CI")
		}
		t.Skip("SKINS_TEST_DSN is not set: the integration test needs a MySQL server")
	}
	return config.Config{
		DSN:               dsn,
		StorageDir:        t.TempDir(),
		DBMaxOpen:         5,
		DBMaxIdle:         2,
		DBConnMaxLifetime: time.Minute,
		ShutdownTimeout:   time.Second,
	}
}

// TestMigrateCreatesTheContractSchema is the integration test: a real MySQL
// server, the real migrations, and the tables of docs/CONTRACT-SKINS.md §3,
// asked of the server rather than assumed.
func TestMigrateCreatesTheContractSchema(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)

	database, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := database.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// A second start applies nothing and reports nothing.
	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("the second Migrate: %v", err)
	}

	tables := tablesOf(t, database)
	for _, want := range []string{
		"users", "skins", "skin_history", "link_codes", "tokens", "oauth_states",
		"capes", "schema_migrations",
	} {
		if !tables[want] {
			t.Fatalf("the migrations did not create %q (the server has %v)", want, keys(tables))
		}
	}

	requireColumns(t, database, "users", "id")
	requireColumns(t, database, "users", "nebula_uuid")
	requireColumns(t, database, "users", "display_name")
	requireColumns(t, database, "users", "account_type")
	requireColumns(t, database, "users", "account_type")
	requireColumns(t, database, "users", "minecraft_uuid")
	requireColumns(t, database, "users", "current_skin_id")
	requireColumns(t, database, "users", "cape_id")
	requireColumns(t, database, "skins", "owner_id")
	requireColumns(t, database, "skins", "sha256")
	requireColumns(t, database, "skins", "model")
	requireColumns(t, database, "capes", "slug")
	requireColumns(t, database, "capes", "name")
	requireColumns(t, database, "capes", "kind")
	requireColumns(t, database, "capes", "sha256")
	requireColumns(t, database, "capes", "available")
	requireColumns(t, database, "tokens", "user_id")
	requireColumns(t, database, "tokens", "token_hash")
	requireColumns(t, database, "tokens", "expires_at")
	requireColumns(t, database, "tokens", "revoked_at")
	requireColumns(t, database, "link_codes", "state_hash")
	requireColumns(t, database, "link_codes", "minecraft_uuid")
	requireColumns(t, database, "oauth_states", "state_hash")
	requireColumns(t, database, "users", "official_skin")
	requireColumns(t, database, "users", "official_cape")
	// The friends list of §10: both ends of the pair, and the day it was made.
	requireColumns(t, database, "friends", "user_id")
	requireColumns(t, database, "friends", "friend_id")
	requireColumns(t, database, "friends", "created_at")

	var applied int
	if err := database.SQL().QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&applied); err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	// Every embedded migration is recorded once, and the second start above
	// applied nothing: 0001 creates the schema, 0002 adds the digest of a
	// linking code, 0003 adds the cape catalog, 0004 widens the account type,
	// 0005 added the licence and its devices, 0006 adds the named accounts and
	// their official cosmetics, 0007 removes the licence and its devices
	// again, and 0008 adds the friends list.
	//
	// The expected count is the set of migrations this build carries, not a
	// number written here: a step that exists and was not applied is what this
	// check is for, and a literal would fail on every honest addition instead.
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if applied != len(migrations) {
		t.Fatalf("schema_migrations holds %d rows, want %d", applied, len(migrations))
	}
}

// TestOpenRefusesAMalformedDSN proves the service does not start on a DSN the
// driver cannot use.
func TestOpenRefusesAMalformedDSN(t *testing.T) {
	if _, err := Open(context.Background(), config.Config{DSN: "not a mysql dsn"}); err == nil {
		t.Fatal("a malformed DSN must be refused")
	}
}

func tablesOf(t *testing.T, database *DB) map[string]bool {
	t.Helper()
	rows, err := database.SQL().Query(
		"SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()")
	if err != nil {
		t.Fatalf("read information_schema.TABLES: %v", err)
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan a table name: %v", err)
		}
		names[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the table names: %v", err)
	}
	return names
}

func columnsOf(t *testing.T, database *DB, table string) map[string]bool {
	t.Helper()
	rows, err := database.SQL().Query(
		"SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", table)
	if err != nil {
		t.Fatalf("read information_schema.COLUMNS: %v", err)
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan a column name: %v", err)
		}
		names[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the column names: %v", err)
	}
	return names
}

// requireColumns proves one column exists, one call at a time, so the test
// carries no composite literal that has to match gofmt exactly.
func requireColumns(t *testing.T, database *DB, table, column string) {
	t.Helper()
	if !columnsOf(t, database, table)[column] {
		t.Fatalf("%s has no %s column", table, column)
	}
}

func keys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	return out
}

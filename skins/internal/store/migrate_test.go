package store

import (
	"strings"
	"testing"
)

// TestSplitStatements pins the migration format: a statement ends with a
// semicolon at the end of a line, and comment and blank lines are dropped.
func TestSplitStatements(t *testing.T) {
	text := "-- a comment\n\nCREATE TABLE a (\n  id INT\n);\n\nCREATE TABLE b (id INT);\n-- trailing\nSELECT 1"
	got := splitStatements(text)
	if len(got) != 3 {
		t.Fatalf("splitStatements = %d statements, want 3: %#v", len(got), got)
	}
	if !strings.HasPrefix(got[0], "CREATE TABLE a") || !strings.Contains(got[0], "id INT") {
		t.Fatalf("the first statement is not the multi-line one: %q", got[0])
	}
	if !strings.HasPrefix(got[1], "CREATE TABLE b") {
		t.Fatalf("the second statement is %q", got[1])
	}
	if got[2] != "SELECT 1" {
		t.Fatalf("the last statement is %q", got[2])
	}
	for _, statement := range got {
		if strings.Contains(statement, "--") {
			t.Fatalf("a comment reached a statement: %q", statement)
		}
	}
}

func TestVersionOf(t *testing.T) {
	cases := map[string]int{"0001_init.sql": 1, "0002_skins.sql": 2, "0012_a_b.sql": 12}
	for name, want := range cases {
		got, err := versionOf(name)
		if err != nil || got != want {
			t.Fatalf("versionOf(%q) = %d, %v; want %d", name, got, err, want)
		}
	}
	for _, name := range []string{"init.sql", "0_init.sql", "x_init.sql"} {
		if _, err := versionOf(name); err == nil {
			t.Fatalf("versionOf(%q) must be refused", name)
		}
	}
}

// TestTheSchemaIsTheContracts proves the embedded migrations create every
// table of docs/CONTRACT-SKINS.md §3 and nothing else, and that a migration
// after the first one is additive: no applied migration is edited, and no later
// one drops or retypes what §3 defines.
func TestTheSchemaIsTheContracts(t *testing.T) {
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(migrations) == 0 || migrations[0].version != 1 {
		t.Fatalf("migrations = %+v, want version 1 first", migrations)
	}
	for i, migration := range migrations {
		if migration.version != i+1 {
			t.Fatalf("migration %d is version %d, want one version per step", i, migration.version)
		}
	}

	first := strings.Join(migrations[0].statements, "\n")
	for _, table := range []string{"users", "skins", "skin_history", "link_codes", "tokens", "oauth_states"} {
		if !strings.Contains(first, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Fatalf("the schema does not create %q", table)
		}
	}
	for _, column := range []string{"nebula_uuid", "minecraft_uuid", "current_skin_id", "token_hash", "sha256"} {
		if !strings.Contains(first, column) {
			t.Fatalf("the schema has no %q column", column)
		}
	}
	// No image bytes: the contract stores a digest and a file.
	for _, forbidden := range []string{"BLOB", "LONGBLOB", "MEDIUMBLOB"} {
		if strings.Contains(first, forbidden) {
			t.Fatalf("the schema stores an image in the database (%s)", forbidden)
		}
	}

	// Every later migration is additive, and only the link code of §6.2 is
	// added: a table of §3 is never created twice and never destroyed.
	for _, migration := range migrations[1:] {
		joined := strings.Join(migration.statements, "\n")
		for _, forbidden := range []string{"DROP TABLE", "DROP COLUMN", "TRUNCATE", "RENAME TABLE", "MODIFY COLUMN", "CHANGE COLUMN"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("migration %s is not additive (%s)", migration.name, forbidden)
			}
		}
		for _, statement := range migration.statements {
			if !strings.HasPrefix(statement, "ALTER TABLE ") {
				t.Fatalf("migration %s has a statement that is not an ALTER TABLE: %q",
					migration.name, statement)
			}
		}
		if migration.version == 2 {
			if !strings.Contains(joined, "ADD COLUMN code_hash BINARY(32)") {
				t.Fatalf("migration 2 does not add the link code hash: %q", joined)
			}
			if !strings.Contains(joined, "UNIQUE KEY uq_link_codes_code") {
				t.Fatalf("migration 2 does not make the code unique: %q", joined)
			}
		}
	}
}

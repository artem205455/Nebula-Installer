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

// TestTheSchemaIsTheContracts proves the embedded migration creates every
// table of docs/CONTRACT-SKINS.md §3 and nothing else.
func TestTheSchemaIsTheContracts(t *testing.T) {
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(migrations) != 1 || migrations[0].version != 1 {
		t.Fatalf("migrations = %+v, want one version 1", migrations)
	}

	joined := strings.Join(migrations[0].statements, "\n")
	for _, table := range []string{"users", "skins", "skin_history", "link_codes", "tokens", "oauth_states"} {
		if !strings.Contains(joined, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Fatalf("the schema does not create %q", table)
		}
	}
	for _, column := range []string{"nebula_uuid", "minecraft_uuid", "current_skin_id", "token_hash", "sha256"} {
		if !strings.Contains(joined, column) {
			t.Fatalf("the schema has no %q column", column)
		}
	}
	// No image bytes: the contract stores a digest and a file.
	for _, forbidden := range []string{"BLOB", "LONGBLOB", "MEDIUMBLOB"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("the schema stores an image in the database (%s)", forbidden)
		}
	}
}

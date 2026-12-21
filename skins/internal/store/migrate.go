package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

// migrations holds the SQL of docs/CONTRACT-SKINS.md §3, one file per version.
//
//go:embed migrations/*.sql
var migrationFS embed.FS

// schemaMigrationsSQL records which migrations were applied. It is created by
// code, not by a migration, so a fresh database and an old one agree.
const schemaMigrationsSQL = `CREATE TABLE IF NOT EXISTS schema_migrations (
  version    INT UNSIGNED NOT NULL,
  name       VARCHAR(255) NOT NULL,
  applied_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (version)
) ENGINE=InnoDB`

// lockName is the advisory lock one migration run holds.
const lockName = "nebula_skins_migrate"

// migration is one file: its version, its name and its statements in order.
type migration struct {
	version    int
	name       string
	statements []string
}

// Migrate applies every migration that is not recorded yet, in version order,
// under an advisory lock so two starts cannot run one at the same time.
//
// The lock is taken and released on one connection: GET_LOCK is a property of
// the MySQL session, so a release on another pooled connection would leave the
// lock held. The statements run on that same connection for the same reason.
func Migrate(ctx context.Context, d *DB) error {
	if d == nil || d.db == nil {
		return errors.New("store: no database")
	}
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: take a connection for the migrations: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, schemaMigrationsSQL); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	release, err := lock(ctx, conn)
	if err != nil {
		return err
	}
	defer release()

	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		for _, statement := range m.statements {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
		}
		if _, err := conn.ExecContext(ctx,
			"INSERT INTO schema_migrations (version, name) VALUES (?, ?)", m.version, m.name); err != nil {
			return fmt.Errorf("record migration %s: %w", m.name, err)
		}
	}
	return nil
}

// loadMigrations reads and parses the embedded files, in version order.
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read the migrations: %w", err)
	}
	out := make([]migration, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version, err := versionOf(entry.Name())
		if err != nil {
			return nil, err
		}
		data, err := fs.ReadFile(migrationFS, "migrations/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", entry.Name(), err)
		}
		statements := splitStatements(string(data))
		if len(statements) == 0 {
			return nil, fmt.Errorf("migration %s has no statements", entry.Name())
		}
		out = append(out, migration{version: version, name: entry.Name(), statements: statements})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// versionOf reads the version from a file named <version>_<name>.sql.
func versionOf(name string) (int, error) {
	prefix, _, found := strings.Cut(name, "_")
	if !found {
		return 0, fmt.Errorf("migration %q does not start with a version", name)
	}
	version, err := strconv.Atoi(prefix)
	if err != nil || version < 1 {
		return 0, fmt.Errorf("migration %q has no version before the underscore", name)
	}
	return version, nil
}

// splitStatements splits a migration into statements.
//
// A statement ends with a semicolon at the end of a line; comment lines and
// blank lines are dropped. The migrations are written that way, and the format
// is documented in migrations/0001_init.sql.
func splitStatements(text string) []string {
	var statements []string
	var current strings.Builder
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		current.WriteString(line)
		current.WriteByte('\n')
		if strings.HasSuffix(trimmed, ";") {
			statements = append(statements, strings.TrimSpace(current.String()))
			current.Reset()
		}
	}
	if rest := strings.TrimSpace(current.String()); rest != "" {
		statements = append(statements, rest)
	}
	return statements
}

// appliedVersions reads what the database already has, through the connection
// that holds the lock.
func appliedVersions(ctx context.Context, conn *sql.Conn) (map[int]bool, error) {
	rows, err := conn.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := map[int]bool{}
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		applied[version] = true
	}
	return applied, rows.Err()
}

// lock takes the advisory lock one migration run holds, on the connection it
// is taken on and released on.
func lock(ctx context.Context, conn *sql.Conn) (func(), error) {
	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 30)", lockName).Scan(&acquired); err != nil {
		return nil, fmt.Errorf("take the migration lock: %w", err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return nil, errors.New("another migration is running")
	}
	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// A failed release is not fatal: the lock goes away with the
		// connection, and the next run takes it again.
		_, _ = conn.ExecContext(releaseCtx, "SELECT RELEASE_LOCK(?)", lockName)
	}, nil
}

// Package store is Nebula Skins' MySQL access: one pool, the migrations of
// docs/CONTRACT-SKINS.md §3, and the check the service reports through
// /healthz.
//
// The schema is the contract's, not this package's: every table, column and
// key name comes from §3, and a migration never invents one. Every statement
// is executed with parameters; nothing is built by joining strings.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	// The MySQL driver registers itself for database/sql.
	_ "github.com/go-sql-driver/mysql"

	"github.com/nebula-client/installer/skins/internal/config"
)

// DB is the service's database handle.
type DB struct {
	db *sql.DB
}

// Open opens the pool and proves that the server answers. A service that cannot
// reach its database refuses to start: answering 503 forever is not a service.
func Open(ctx context.Context, cfg config.Config) (*DB, error) {
	db, err := sql.Open("mysql", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	db.SetMaxOpenConns(cfg.DBMaxOpen)
	db.SetMaxIdleConns(cfg.DBMaxIdle)
	db.SetConnMaxLifetime(cfg.DBConnMaxLifetime)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("the database does not answer: %w", err)
	}
	return &DB{db: db}, nil
}

// Ping is what /healthz reports.
func (d *DB) Ping(ctx context.Context) error {
	if d == nil || d.db == nil {
		return errors.New("no database")
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return d.db.PingContext(pingCtx)
}

// SQL is the handle the repositories of the next stages use.
func (d *DB) SQL() *sql.DB {
	if d == nil {
		return nil
	}
	return d.db
}

// Close releases the pool.
func (d *DB) Close() error {
	if d == nil || d.db == nil {
		return nil
	}
	return d.db.Close()
}

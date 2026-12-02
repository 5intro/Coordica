package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
)

// OpenReadOnly opens an existing ledger without initializing or migrating it.
func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("read-only database path must be absolute")
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=busy_timeout%285000%29"}
	if !strings.HasPrefix(uri.Path, "/") {
		uri.Path = "/" + uri.Path
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err := db.QueryRowContext(ctx, "SELECT version FROM schema_version").Scan(&version); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if version != 1 {
		return nil, errors.Join(errors.New("unsupported database schema"), db.Close())
	}
	return &Store{db: db, changes: make(chan struct{})}, nil
}

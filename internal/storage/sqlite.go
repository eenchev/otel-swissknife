package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/eenchev/otel-swissknife/internal/numutil"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver
)

// SQLite keeps captures and the stats history in one database file.
// Items have an index on (capture, time), for time ranges.
type SQLite struct{ db *sql.DB }

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS captures (id TEXT PRIMARY KEY, meta BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS items (
	capture TEXT NOT NULL,
	seq     INTEGER NOT NULL,
	time    INTEGER NOT NULL,
	data    BLOB NOT NULL,
	PRIMARY KEY (capture, seq)
);
CREATE INDEX IF NOT EXISTS items_time ON items (capture, time);
CREATE TABLE IF NOT EXISTS history (
	step INTEGER NOT NULL,
	time INTEGER NOT NULL,
	data BLOB NOT NULL,
	PRIMARY KEY (step, time)
);`

// OpenSQLite opens (and makes, if necessary) the database at path.
func OpenSQLite(path string) (*SQLite, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(context.Background(), sqliteSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLite{db: db}, nil
}

// Save writes the metadata, adds the new items and removes the items that
// the capture no longer has. Items already stored are not written again.
func (s *SQLite) Save(c Capture) (err error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.ExecContext(ctx, `INSERT INTO captures (id, meta) VALUES (?, ?)
		ON CONFLICT (id) DO UPDATE SET meta = excluded.meta`, c.ID, []byte(c.Meta)); err != nil {
		return err
	}
	// Items are newest first; the capture keeps every item from the
	// oldest one on.
	oldest := uint64(math.MaxInt64)
	if n := len(c.Items); n > 0 {
		oldest = c.Items[n-1].Seq
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM items WHERE capture = ? AND seq < ?`, c.ID, numutil.I64(oldest))
	if err != nil {
		return err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO items (capture, seq, time, data) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, it := range c.Items {
		if _, err = ins.ExecContext(ctx, c.ID, numutil.I64(it.Seq), it.Time.UnixNano(), []byte(it.Data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Load reads every capture with its items.
func (s *SQLite) Load() ([]Capture, error) {
	out, err := s.captures()
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Items, err = s.items(out[i].ID, time.Time{}, time.Time{}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Get reads one capture with its items.
func (s *SQLite) Get(id string) (Capture, error) { return s.GetRange(id, time.Time{}, time.Time{}) }

// GetRange reads one capture with its items in [from, to); the time index
// finds them.
func (s *SQLite) GetRange(id string, from, to time.Time) (Capture, error) {
	c := Capture{ID: id}
	var meta []byte
	err := s.db.QueryRowContext(context.Background(), `SELECT meta FROM captures WHERE id = ?`, id).Scan(&meta)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Meta = meta
	c.Items, err = s.items(id, from, to)
	return c, err
}

func (s *SQLite) captures() ([]Capture, error) {
	rows, err := s.db.QueryContext(context.Background(), `SELECT id, meta FROM captures ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Capture
	for rows.Next() {
		var c Capture
		var meta []byte
		if err := rows.Scan(&c.ID, &meta); err != nil {
			return nil, err
		}
		c.Meta = meta
		out = append(out, c)
	}
	return out, rows.Err()
}

// items reads the items of a capture in [from, to), newest first.
func (s *SQLite) items(id string, from, to time.Time) ([]Item, error) {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if !from.IsZero() {
		lo = from.UnixNano()
	}
	if !to.IsZero() {
		hi = to.UnixNano()
	}
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT data FROM items WHERE capture = ? AND time >= ? AND time < ? ORDER BY seq DESC`, id, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		it, err := NewItem(json.RawMessage(data))
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Delete removes a capture and its items.
func (s *SQLite) Delete(id string) error {
	_, err := s.db.ExecContext(context.Background(),
		`DELETE FROM items WHERE capture = ?; DELETE FROM captures WHERE id = ?`, id, id)
	return err
}

// Close closes the database.
func (s *SQLite) Close() error { return s.db.Close() }

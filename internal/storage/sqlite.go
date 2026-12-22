package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/eenchev/otel-swissknife/internal/numutil"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver
)

// SQLite keeps captures and the stats history in one database file. One
// process owns the file: a database is never shared between ingestors.
// Each partition (a writer: ingestor and boot) has a row in parts and
// its items in items, with an index on (capture, time) for time ranges.
type SQLite struct {
	db *sql.DB
	w  Identity
}

// sqliteVersion is the schema version in PRAGMA user_version. Version 0
// is the schema before partitions (captures and items without partition
// columns); migrateSQLite moves it to version 2.
const sqliteVersion = 2

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS parts (
	capture  TEXT NOT NULL,
	ingestor TEXT NOT NULL,
	boot     TEXT NOT NULL,
	tenant   TEXT NOT NULL,
	meta     BLOB NOT NULL,
	PRIMARY KEY (capture, ingestor, boot)
);
CREATE TABLE IF NOT EXISTS items (
	capture  TEXT NOT NULL,
	ingestor TEXT NOT NULL,
	boot     TEXT NOT NULL,
	seq      INTEGER NOT NULL,
	time     INTEGER NOT NULL,
	data     BLOB NOT NULL,
	PRIMARY KEY (capture, ingestor, boot, seq)
);
CREATE INDEX IF NOT EXISTS items_time ON items (capture, time);
CREATE TABLE IF NOT EXISTS history (
	step INTEGER NOT NULL,
	time INTEGER NOT NULL,
	data BLOB NOT NULL,
	PRIMARY KEY (step, time)
);`

// sqliteMigration moves the data of schema 0 into the empty partition
// (ingestor "", boot ""), in one transaction.
const sqliteMigration = `
ALTER TABLE items RENAME TO items_v0;
DROP INDEX IF EXISTS items_time;
` + sqliteSchema + `
INSERT INTO parts (capture, ingestor, boot, tenant, meta)
	SELECT id, '', '', '` + DefaultTenant + `', meta FROM captures;
INSERT INTO items (capture, ingestor, boot, seq, time, data) SELECT capture, '', '', seq, time, data FROM items_v0;
DROP TABLE items_v0;
DROP TABLE captures;`

// OpenSQLite opens (and makes or migrates, if necessary) the database at
// path; the store writes the partition of w.
func OpenSQLite(path string, w Identity) (*SQLite, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrateSQLite(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &SQLite{db: db, w: w}, nil
}

// migrateSQLite makes the schema, or moves an older schema to the
// current one, in one transaction.
func migrateSQLite(db *sql.DB) (err error) {
	ctx := context.Background()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > sqliteVersion {
		return fmt.Errorf("database schema %d is newer than this release (%d)", version, sqliteVersion)
	}
	var old int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'captures'`).Scan(&old); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	script := sqliteSchema
	if version < sqliteVersion && old > 0 {
		script = sqliteMigration
	}
	if _, err = tx.ExecContext(ctx, script); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, sqliteVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Writer is the identity whose partition Save writes.
func (s *SQLite) Writer() Identity { return s.w }

// Owns is true for all partitions: one process owns the database. Its
// instance id can change, because it is new at each start without data_dir.
func (*SQLite) Owns(Part) bool { return true }

// Save writes the metadata of the writer's partition, adds the new items
// and removes the items that the capture no longer has. Items already
// stored are not written again. Other partitions do not change.
func (s *SQLite) Save(c Capture) (err error) {
	w := s.w
	if err := w.check(); err != nil {
		return fmt.Errorf("the store has no writer: %w", err)
	}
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
	if _, err = tx.ExecContext(ctx, `INSERT INTO parts (capture, ingestor, boot, tenant, meta) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (capture, ingestor, boot) DO UPDATE SET meta = excluded.meta`,
		c.ID, w.Ingestor, w.Boot, w.Tenant, []byte(c.Meta)); err != nil {
		return err
	}
	// Items are newest first; the capture keeps every item from the
	// oldest one on.
	oldest := uint64(math.MaxInt64)
	if n := len(c.Items); n > 0 {
		oldest = c.Items[n-1].Seq
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM items WHERE capture = ? AND ingestor = ? AND boot = ? AND seq < ?`,
		c.ID, w.Ingestor, w.Boot, numutil.I64(oldest))
	if err != nil {
		return err
	}
	ins, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO items (capture, ingestor, boot, seq, time, data) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	have, err := storedSeqs(ctx, tx, c.ID, w.Part)
	if err != nil {
		return err
	}
	for _, it := range c.Items {
		if have[it.Seq] {
			continue
		}
		data, derr := it.data()
		if derr != nil {
			return fmt.Errorf("capture %s item %d: %w", c.ID, it.Seq, derr)
		}
		_, err = ins.ExecContext(ctx, c.ID, w.Ingestor, w.Boot, numutil.I64(it.Seq), it.Time.UnixNano(), []byte(data))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// storedSeqs are the items of a partition that the database has.
func storedSeqs(ctx context.Context, tx *sql.Tx, id string, p Part) (map[uint64]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT seq FROM items WHERE capture = ? AND ingestor = ? AND boot = ?`,
		id, p.Ingestor, p.Boot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint64]bool{}
	for rows.Next() {
		var seq uint64
		if err := rows.Scan(&seq); err != nil {
			return nil, err
		}
		out[seq] = true
	}
	return out, rows.Err()
}

// Load reads every partition with its items.
func (s *SQLite) Load() ([]Capture, error) {
	out, err := s.parts("")
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Items, err = s.items(out[i].ID, out[i].Origin.Part, time.Time{}, time.Time{}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetRange reads every partition of one capture with its items in
// [from, to); the time index finds them.
func (s *SQLite) GetRange(id string, from, to time.Time) ([]Capture, error) {
	out, err := s.parts(id)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	for i := range out {
		if out[i].Items, err = s.items(id, out[i].Origin.Part, from, to); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadPartition reads one partition with its items in [from, to).
func (s *SQLite) ReadPartition(id string, p Part, from, to time.Time) (Capture, error) {
	c := Capture{ID: id}
	var tenant string
	var meta []byte
	err := s.db.QueryRowContext(context.Background(),
		`SELECT tenant, meta FROM parts WHERE capture = ? AND ingestor = ? AND boot = ?`,
		id, p.Ingestor, p.Boot).Scan(&tenant, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Origin, c.Meta = originOf(p, tenant), meta
	c.Items, err = s.items(id, p, from, to)
	return c, err
}

// parts reads the partitions (without items) of one capture, or of all
// captures when id is "".
func (s *SQLite) parts(id string) ([]Capture, error) {
	rows, err := s.db.QueryContext(context.Background(), `SELECT capture, ingestor, boot, tenant, meta FROM parts
		WHERE ? = '' OR capture = ? ORDER BY capture, ingestor, boot`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Capture
	for rows.Next() {
		var c Capture
		var tenant string
		var meta []byte
		if err := rows.Scan(&c.ID, &c.Origin.Ingestor, &c.Origin.Boot, &tenant, &meta); err != nil {
			return nil, err
		}
		c.Origin.Tenant, c.Meta = tenant, meta
		out = append(out, c)
	}
	return out, rows.Err()
}

// items reads the items of a partition in [from, to), newest first.
func (s *SQLite) items(id string, p Part, from, to time.Time) ([]Item, error) {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if !from.IsZero() {
		lo = from.UnixNano()
	}
	if !to.IsZero() {
		hi = to.UnixNano()
	}
	rows, err := s.db.QueryContext(context.Background(), `SELECT data FROM items
		WHERE capture = ? AND ingestor = ? AND boot = ? AND time >= ? AND time < ? ORDER BY seq DESC`,
		id, p.Ingestor, p.Boot, lo, hi)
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

// DeletePartition removes one partition and its items.
func (s *SQLite) DeletePartition(id string, p Part) error {
	_, err := s.db.ExecContext(context.Background(), `
DELETE FROM items WHERE capture = ? AND ingestor = ? AND boot = ?;
DELETE FROM parts WHERE capture = ? AND ingestor = ? AND boot = ?`,
		id, p.Ingestor, p.Boot, id, p.Ingestor, p.Boot)
	return err
}

// Delete removes a capture: all its partitions and items.
func (s *SQLite) Delete(id string) error {
	_, err := s.db.ExecContext(context.Background(),
		`DELETE FROM items WHERE capture = ?; DELETE FROM parts WHERE capture = ?`, id, id)
	return err
}

// Stats counts the items of each partition.
func (s *SQLite) Stats() (Stats, error) {
	out := Stats{Type: TypeSQLite, Writer: s.w, Captures: []CaptureStats{}}
	parts, err := s.partStats("")
	if err != nil {
		return out, err
	}
	for len(parts) > 0 {
		n := 1
		for n < len(parts) && parts[n].id == parts[0].id {
			n++
		}
		ps := make([]PartStats, n)
		for i := range n {
			ps[i] = parts[i].PartStats
		}
		out.Captures = append(out.Captures, sum(parts[0].id, ps))
		parts = parts[n:]
	}
	return out, nil
}

// Partitions counts the items of each partition of one capture.
func (s *SQLite) Partitions(id string) ([]PartStats, error) {
	parts, err := s.partStats(id)
	if err != nil {
		return nil, err
	}
	out := make([]PartStats, len(parts))
	for i, p := range parts {
		out[i] = p.PartStats
	}
	return out, nil
}

type sqlitePart struct {
	id string
	PartStats
}

// partStats counts the items of the partitions of one capture, or of all
// captures when id is "".
func (s *SQLite) partStats(id string) ([]sqlitePart, error) {
	rows, err := s.db.QueryContext(context.Background(), `
SELECT p.capture, p.ingestor, p.boot, p.tenant, p.meta,
	COUNT(i.seq), COALESCE(SUM(LENGTH(i.data)), 0), MIN(i.time), MAX(i.time)
FROM parts p LEFT JOIN items i ON i.capture = p.capture AND i.ingestor = p.ingestor AND i.boot = p.boot
WHERE ? = '' OR p.capture = ?
GROUP BY p.capture, p.ingestor, p.boot ORDER BY p.capture, p.ingestor, p.boot`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sqlitePart
	for rows.Next() {
		var p sqlitePart
		var lo, hi *int64
		if err := rows.Scan(&p.id, &p.Ingestor, &p.Boot, &p.Tenant, &p.Meta, &p.Items, &p.Bytes, &lo, &hi); err != nil {
			return nil, err
		}
		if lo != nil && hi != nil {
			p.From, p.To = time.Unix(0, *lo).UTC(), time.Unix(0, *hi).UTC()
			p.Modified = p.To
		} else {
			p.Modified = bootTime(p.Boot)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage stats: %w", err)
	}
	return out, nil
}

// Close closes the database.
func (s *SQLite) Close() error { return s.db.Close() }

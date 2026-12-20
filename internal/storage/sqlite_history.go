package storage

import (
	"context"
	"encoding/json"
	"math"
	"time"
)

// Append implements History: a row with the same step and time is
// replaced.
func (s *SQLite) Append(step time.Duration, rows []HistoryRow) (err error) {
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
	ins, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO history (step, time, data) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, r := range rows {
		if _, err = ins.ExecContext(ctx, int64(step/time.Second), r.Time.Unix(), []byte(r.Data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Read implements History.
func (s *SQLite) Read(step time.Duration, from, to time.Time) ([]HistoryRow, error) {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if !from.IsZero() {
		lo = from.Unix()
	}
	if !to.IsZero() {
		hi = to.Unix()
	}
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT time, data FROM history WHERE step = ? AND time >= ? AND time < ? ORDER BY time`,
		int64(step/time.Second), lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryRow
	for rows.Next() {
		var t int64
		var data []byte
		if err := rows.Scan(&t, &data); err != nil {
			return nil, err
		}
		out = append(out, HistoryRow{Time: time.Unix(t, 0).UTC(), Data: json.RawMessage(data)})
	}
	return out, rows.Err()
}

// Prune implements History.
func (s *SQLite) Prune(step time.Duration, before time.Time) error {
	_, err := s.db.ExecContext(context.Background(), `DELETE FROM history WHERE step = ? AND time < ?`,
		int64(step/time.Second), before.Unix())
	return err
}

// Clear implements History.
func (s *SQLite) Clear() error {
	_, err := s.db.ExecContext(context.Background(), `DELETE FROM history`)
	return err
}

// Usage implements History.
func (s *SQLite) Usage() ([]HistoryUsage, error) {
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT step, COUNT(*), COALESCE(SUM(LENGTH(data)), 0), MIN(time) FROM history GROUP BY step ORDER BY step`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryUsage{}
	for rows.Next() {
		var step, from int64
		var u HistoryUsage
		if err := rows.Scan(&step, &u.Rows, &u.Bytes, &from); err != nil {
			return nil, err
		}
		u.Step, u.From = time.Duration(step)*time.Second, time.Unix(from, 0).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

package main

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type history struct {
	db         *sql.DB
	maxEntries int
}

type change struct {
	Instance, Check, Before, BeforeCode, After, AfterCode, From, Until string
}

func openHistory(path string, maxEntries int) (*history, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=3000&_txlock=immediate"}
	db, err := sql.Open("sqlite3", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS changes (
			id INTEGER PRIMARY KEY,
			instance TEXT NOT NULL,
			subject TEXT NOT NULL,
			observed_ms INTEGER NOT NULL,
			before_label TEXT NOT NULL,
			before_code TEXT NOT NULL,
			label TEXT NOT NULL,
			code TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS changes_subject ON changes(instance, subject, id)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &history{db: db, maxEntries: maxEntries}, nil
}

func (h *history) close() { h.db.Close() }

func (h *history) record(instance string, at time.Time, r *report, pollError error) error {
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	previous, err := previousStates(tx, instance)
	if err != nil {
		return err
	}
	// An empty subject identifies the Monit connection. Check names are nonempty.
	current := map[string]state{"": {"Reachable", ""}}
	if pollError != nil {
		current[""] = state{"Unavailable", pollError.Error()}
	} else {
		for _, c := range r.Checks {
			current[c.Name] = c.State()
		}
		for name := range previous {
			if _, found := current[name]; !found {
				current[name] = state{"Removed", ""}
			}
		}
	}
	for name, next := range current {
		before := previous[name]
		if before == next {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO changes(instance, subject, observed_ms, before_label, before_code, label, code)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, instance, name, at.UnixMilli(),
			before.Label, before.Code, next.Label, next.Code); err != nil {
			return err
		}
	}
	if h.maxEntries > 0 {
		// Keep the newest observations and the latest state of every subject,
		// so pruning cannot cause a false transition on the next poll.
		if _, err := tx.Exec(`DELETE FROM changes
			WHERE id < (SELECT id FROM changes ORDER BY id DESC LIMIT 1 OFFSET ?)
			AND id NOT IN (SELECT MAX(id) FROM changes GROUP BY instance, subject)`, h.maxEntries-1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func previousStates(tx *sql.Tx, instance string) (map[string]state, error) {
	rows, err := tx.Query(`SELECT subject, label, code FROM changes
		WHERE id IN (SELECT MAX(id) FROM changes WHERE instance = ? GROUP BY subject)`, instance)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]state{}
	for rows.Next() {
		var name string
		var previous state
		if err := rows.Scan(&name, &previous.Label, &previous.Code); err != nil {
			return nil, err
		}
		states[name] = previous
	}
	return states, rows.Err()
}

func (h *history) list(instance, subject string, filterSubject, intervals bool) ([]change, error) {
	return h.listLimit(instance, subject, filterSubject, intervals, 100)
}

func (h *history) listLimit(instance, subject string, filterSubject, intervals bool, limit int) ([]change, error) {
	query := `SELECT instance, subject, before_label, before_code, label, code, observed_ms, NULL FROM changes
		WHERE (? = '' OR instance = ?) AND (NOT ? OR subject = ?) AND before_label <> ''
		ORDER BY id DESC LIMIT ?`
	if intervals {
		query = `SELECT instance, subject, before_label, before_code, label, code, observed_ms, until_ms
			FROM (SELECT *, LEAD(observed_ms) OVER (PARTITION BY instance, subject ORDER BY id) AS until_ms
			FROM changes WHERE (? = '' OR instance = ?) AND (NOT ? OR subject = ?))
			ORDER BY id DESC LIMIT ?`
	}
	rows, err := h.db.Query(query, instance, instance, filterSubject, subject, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []change
	for rows.Next() {
		var c change
		var observed int64
		var until sql.NullInt64
		if err := rows.Scan(&c.Instance, &c.Check, &c.Before, &c.BeforeCode, &c.After, &c.AfterCode, &observed, &until); err != nil {
			return nil, err
		}
		const layout = "02 Jan 2006 15:04:05 UTC"
		c.From = time.UnixMilli(observed).UTC().Format(layout)
		if until.Valid {
			c.Until = time.UnixMilli(until.Int64).UTC().Format(layout)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

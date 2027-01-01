// Package store persists state in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraakdock/sraakdock/internal/model"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// migrations are applied in order; never edit an entry once released.
var migrations = []string{
	`CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK (id = 1), data TEXT NOT NULL);
	 CREATE TABLE apps (name TEXT PRIMARY KEY, data TEXT NOT NULL);
	 CREATE TABLE projects (id TEXT PRIMARY KEY, data TEXT NOT NULL);
	 CREATE TABLE registries (id TEXT PRIMARY KEY, data TEXT NOT NULL);
	 CREATE TABLE sessions (hash TEXT PRIMARY KEY, expires INTEGER NOT NULL);
	 CREATE TABLE builds (
	   id INTEGER PRIMARY KEY AUTOINCREMENT,
	   app TEXT NOT NULL, version INTEGER NOT NULL, status TEXT NOT NULL,
	   source TEXT NOT NULL, image TEXT NOT NULL DEFAULT '', git_hash TEXT NOT NULL DEFAULT '',
	   created INTEGER NOT NULL, finished INTEGER NOT NULL DEFAULT 0,
	   log TEXT NOT NULL DEFAULT '', UNIQUE (app, version));`,
	`ALTER TABLE builds ADD COLUMN ports TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE databases (name TEXT PRIMARY KEY, data TEXT NOT NULL)`,
}

type Store struct {
	db *sql.DB
	mu sync.Mutex // serialises read-modify-write of settings
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	return s, s.migrate()
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func getDoc[T any](s *Store, query string, args ...any) (*T, error) {
	var raw string
	err := s.db.QueryRow(query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v := new(T)
	return v, json.Unmarshal([]byte(raw), v)
}

func listDocs[T any](s *Store, query string) ([]*T, error) {
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		v := new(T)
		if err := json.Unmarshal([]byte(raw), v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) putDoc(query, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, key, string(b))
	return err
}

func (s *Store) Settings() (model.Settings, error) {
	v, err := getDoc[model.Settings](s, `SELECT data FROM settings WHERE id = 1`)
	if errors.Is(err, ErrNotFound) {
		return model.Settings{}, nil
	}
	if err != nil {
		return model.Settings{}, err
	}
	return *v, nil
}

// UpdateSettings applies fn atomically.
func (s *Store) UpdateSettings(fn func(*model.Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.Settings()
	if err != nil {
		return err
	}
	if err := fn(&v); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings (id, data) VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET data = excluded.data`, string(b))
	return err
}

func (s *Store) App(name string) (*model.App, error) {
	return getDoc[model.App](s, `SELECT data FROM apps WHERE name = ?`, name)
}

func (s *Store) Apps() ([]*model.App, error) {
	return listDocs[model.App](s, `SELECT data FROM apps ORDER BY name`)
}

func (s *Store) PutApp(a *model.App) error {
	return s.putDoc(`INSERT INTO apps (name, data) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET data = excluded.data`, a.Name, a)
}

func (s *Store) RenameApp(old string, a *model.App) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE apps SET name = ?, data = ? WHERE name = ?`, a.Name, string(b), old); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE builds SET app = ? WHERE app = ?`, a.Name, old); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteApp(name string) error {
	if _, err := s.db.Exec(`DELETE FROM builds WHERE app = ?`, name); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM apps WHERE name = ?`, name)
	return err
}

func (s *Store) Projects() ([]*model.Project, error) {
	return listDocs[model.Project](s, `SELECT data FROM projects ORDER BY id`)
}

func (s *Store) PutProject(p *model.Project) error {
	return s.putDoc(`INSERT INTO projects (id, data) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET data = excluded.data`, p.ID, p)
}

func (s *Store) DeleteProject(id string) error {
	_, err := s.db.Exec(`DELETE FROM projects WHERE id = ?`, id)
	return err
}

func (s *Store) Registries() ([]*model.Registry, error) {
	return listDocs[model.Registry](s, `SELECT data FROM registries ORDER BY id`)
}

func (s *Store) Registry(id string) (*model.Registry, error) {
	return getDoc[model.Registry](s, `SELECT data FROM registries WHERE id = ?`, id)
}

func (s *Store) PutRegistry(r *model.Registry) error {
	return s.putDoc(`INSERT INTO registries (id, data) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET data = excluded.data`, r.ID, r)
}

func (s *Store) DeleteRegistry(id string) error {
	_, err := s.db.Exec(`DELETE FROM registries WHERE id = ?`, id)
	return err
}

func (s *Store) DatabaseServers() ([]*model.DatabaseServer, error) {
	return listDocs[model.DatabaseServer](s, `SELECT data FROM databases ORDER BY name`)
}

func (s *Store) DatabaseServer(name string) (*model.DatabaseServer, error) {
	return getDoc[model.DatabaseServer](s, `SELECT data FROM databases WHERE name = ?`, name)
}

func (s *Store) PutDatabaseServer(d *model.DatabaseServer) error {
	return s.putDoc(`INSERT INTO databases (name, data) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET data = excluded.data`, d.Name, d)
}

func (s *Store) DeleteDatabaseServer(name string) error {
	_, err := s.db.Exec(`DELETE FROM databases WHERE name = ?`, name)
	return err
}

func (s *Store) AddSession(hash string, expires time.Time) error {
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, time.Now().Unix()); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO sessions (hash, expires) VALUES (?, ?)`, hash, expires.Unix())
	return err
}

func (s *Store) SessionValid(hash string) bool {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE hash = ? AND expires > ?`, hash, time.Now().Unix()).Scan(&n)
	return err == nil && n == 1
}

func (s *Store) DeleteSession(hash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE hash = ?`, hash)
	return err
}

func (s *Store) DeleteAllSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions`)
	return err
}

const buildCols = `id, app, version, status, source, image, git_hash, created, finished, ports`

func scanBuild(row interface{ Scan(...any) error }) (*model.Build, error) {
	var b model.Build
	var src, ports string
	var created, finished int64
	if err := row.Scan(&b.ID, &b.App, &b.Version, &b.Status, &src, &b.Image, &b.GitHash, &created, &finished, &ports); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(src), &b.Source); err != nil {
		return nil, err
	}
	b.SourceType = b.Source.Type
	b.CreatedAt = time.Unix(created, 0).UTC()
	if finished > 0 {
		t := time.Unix(finished, 0).UTC()
		b.FinishedAt = &t
	}
	if ports != "" {
		if err := json.Unmarshal([]byte(ports), &b.Ports); err != nil {
			return nil, err
		}
	}
	return &b, nil
}

// AddBuild queues a build with the next version number of the app.
func (s *Store) AddBuild(app string, src model.Source) (*model.Build, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	res, err := s.db.Exec(`INSERT INTO builds (app, version, status, source, git_hash, created)
		SELECT ?, COALESCE(MAX(version), 0) + 1, ?, ?, ?, ? FROM builds WHERE app = ?`,
		app, model.BuildQueued, string(raw), src.GitHash, time.Now().Unix(), app)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.Build(id)
}

func (s *Store) Build(id int64) (*model.Build, error) {
	return scanBuild(s.db.QueryRow(`SELECT `+buildCols+` FROM builds WHERE id = ?`, id))
}

func (s *Store) BuildByVersion(app string, version int) (*model.Build, error) {
	return scanBuild(s.db.QueryRow(`SELECT `+buildCols+` FROM builds WHERE app = ? AND version = ?`, app, version))
}

func (s *Store) Builds(app string) ([]*model.Build, error) {
	rows, err := s.db.Query(`SELECT `+buildCols+` FROM builds WHERE app = ? ORDER BY version DESC`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Build{}
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) NextQueued() (*model.Build, error) {
	return scanBuild(s.db.QueryRow(`SELECT `+buildCols+` FROM builds WHERE status = ? ORDER BY id LIMIT 1`, model.BuildQueued))
}

// ActiveBuilds lists the builds running or waiting, in the order they run.
func (s *Store) ActiveBuilds() ([]*model.Build, error) {
	rows, err := s.db.Query(`SELECT `+buildCols+` FROM builds WHERE status IN (?, ?) ORDER BY id`, model.BuildRunning, model.BuildQueued)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Build
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) SetBuild(b *model.Build) error {
	var finished int64
	if b.FinishedAt != nil {
		finished = b.FinishedAt.Unix()
	}
	ports, err := json.Marshal(b.Ports)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE builds SET status = ?, image = ?, git_hash = ?, finished = ?, ports = ? WHERE id = ?`,
		b.Status, b.Image, b.GitHash, finished, string(ports), b.ID)
	return err
}

func (s *Store) AppendLog(id int64, text string) error {
	// Keep only the last 512 KiB of each log.
	_, err := s.db.Exec(`UPDATE builds SET log = substr(log || ?, -524288) WHERE id = ?`, text, id)
	return err
}

func (s *Store) BuildLog(id int64) (string, error) {
	var log string
	err := s.db.QueryRow(`SELECT log FROM builds WHERE id = ?`, id).Scan(&log)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return log, err
}

// FailInterrupted marks builds cut off by a restart.
func (s *Store) FailInterrupted() error {
	_, err := s.db.Exec(`UPDATE builds SET status = ?, finished = ?, log = log || ? WHERE status = ?`,
		model.BuildFailed, time.Now().Unix(), "\nInterrupted by a restart.\n", model.BuildRunning)
	return err
}

// PruneBuilds keeps the newest keep builds of an app plus the deployed one.
func (s *Store) PruneBuilds(app string, keep, deployed int) error {
	_, err := s.db.Exec(`DELETE FROM builds WHERE app = ? AND version <> ? AND status IN (?, ?)
		AND version <= (SELECT MAX(version) FROM builds WHERE app = ?) - ?`,
		app, deployed, model.BuildSuccess, model.BuildFailed, app, keep)
	return err
}

// RenameImagePrefix rewrites the images of builds that start with old.
func (s *Store) RenameImagePrefix(old, new string) error {
	_, err := s.db.Exec(`UPDATE builds SET image = ? || substr(image, length(?) + 1) WHERE substr(image, 1, length(?)) = ?`,
		new, old, old, old)
	return err
}

// ImagesWithPrefix lists the distinct images of builds that start with prefix.
func (s *Store) ImagesWithPrefix(prefix string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT image FROM builds WHERE substr(image, 1, length(?)) = ?`, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var image string
		if err := rows.Scan(&image); err != nil {
			return nil, err
		}
		out = append(out, image)
	}
	return out, rows.Err()
}

// Package store is the persistence layer for the Heimdall control plane. It
// wraps the sqlc-generated queries (internal/db) behind domain types that use
// Go-native nullability (pointers, maps) and handles JSON (un)marshaling of the
// commands/metadata columns plus timestamp formatting.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/db"
	_ "modernc.org/sqlite"
)

// ErrNotFound is returned by Get* methods when no row matches.
var ErrNotFound = errors.New("not found")

// Store is a handle to the SQLite-backed control-plane database.
type Store struct {
	db *sql.DB
	q  *db.Queries
}

// Open opens (creating if needed) the SQLite database at path and returns a
// Store. WAL + a busy timeout + foreign keys are enabled; connections are
// serialized (SQLite is single-writer) to avoid "database is locked" errors.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)",
		url.PathEscape(path),
	)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	if err := sqlDB.Ping(); err != nil {
		return nil, err
	}
	return &Store{db: sqlDB, q: db.New(sqlDB)}, nil
}

// InitSchema creates the tables/indexes if they do not yet exist.
func (s *Store) InitSchema(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, db.Schema)
	return err
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

// nowRFC3339 is the canonical timestamp format stored in the DB (UTC, RFC3339).
func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// Domain types -----------------------------------------------------------------

// Node is a registered agent host.
type Node struct {
	ID        string
	Name      string
	UUID      string
	Host      string
	Status    string
	FailCount int64
	LastSeen  *string
	CreatedAt string
}

// Service is a declared service instance bound to a node. NodeName/NodeHost are
// populated only by the *WithNode query methods.
type Service struct {
	ID             string
	NodeID         string
	Name           string
	ServiceUUID    string
	RepoURL        *string
	Flake          *string
	Commands       map[string]string
	HealthcheckURL *string
	TriggeredBy    *string
	Status         string
	CreatedAt      string

	NodeName string
	NodeHost string
}

// Operation is an audit-logged deploy/command/teardown/rollback action.
type Operation struct {
	ID            string
	ServiceID     *string
	Type          string
	Status        string
	ServiceName   *string
	Version       *string
	TargetVersion *string
	Message       *string
	Error         *string
	Metadata      map[string]any
	TriggeredBy   *string
	StartedAt     *string
	FinishedAt    *string
	CreatedAt     string
}

// null/pointer helpers ----------------------------------------------------------

func nz(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *p, Valid: true}
}

func ptr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}

// commandsToJSON encodes a commands map to a nullable JSON string.
func commandsToJSON(m map[string]string) sql.NullString {
	if m == nil {
		return sql.NullString{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

// commandsFromJSON decodes the commands column. It tolerates the legacy "[]"
// (empty list) value the Python code wrote for auto-created services.
func commandsFromJSON(n sql.NullString) map[string]string {
	if !n.Valid || n.String == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(n.String), &m); err != nil {
		return nil
	}
	return m
}

func metadataToJSON(m map[string]any) sql.NullString {
	if m == nil {
		return sql.NullString{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

func metadataFromJSON(n sql.NullString) map[string]any {
	if !n.Valid || n.String == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(n.String), &m); err != nil {
		return nil
	}
	return m
}

// model conversions ------------------------------------------------------------

func toNode(n db.Node) Node {
	return Node{
		ID:        n.ID,
		Name:      n.Name,
		UUID:      n.Uuid,
		Host:      n.Host,
		Status:    n.Status,
		FailCount: n.FailCount,
		LastSeen:  ptr(n.LastSeen),
		CreatedAt: n.CreatedAt,
	}
}

func toService(s db.ServiceInstance) Service {
	return Service{
		ID:             s.ID,
		NodeID:         s.NodeID,
		Name:           s.Name,
		ServiceUUID:    s.ServiceUuid,
		RepoURL:        ptr(s.RepoUrl),
		Flake:          ptr(s.Flake),
		Commands:       commandsFromJSON(s.Commands),
		HealthcheckURL: ptr(s.HealthcheckUrl),
		TriggeredBy:    ptr(s.TriggeredBy),
		Status:         s.Status,
		CreatedAt:      s.CreatedAt,
	}
}

func toOperation(o db.Operation) Operation {
	return Operation{
		ID:            o.ID,
		ServiceID:     ptr(o.ServiceID),
		Type:          o.Type,
		Status:        o.Status,
		ServiceName:   ptr(o.ServiceName),
		Version:       ptr(o.Version),
		TargetVersion: ptr(o.TargetVersion),
		Message:       ptr(o.Message),
		Error:         ptr(o.Error),
		Metadata:      metadataFromJSON(o.Metadata),
		TriggeredBy:   ptr(o.TriggeredBy),
		StartedAt:     ptr(o.StartedAt),
		FinishedAt:    ptr(o.FinishedAt),
		CreatedAt:     o.CreatedAt,
	}
}

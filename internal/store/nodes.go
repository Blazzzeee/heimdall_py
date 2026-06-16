package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Blazzzeee/heimdall_py/internal/db"
	"github.com/google/uuid"
)

// CreateNode inserts a new node (status UNKNOWN, fail_count 0).
func (s *Store) CreateNode(ctx context.Context, name, nodeUUID, host string) (Node, error) {
	n, err := s.q.CreateNode(ctx, db.CreateNodeParams{
		ID:        uuid.NewString(),
		Name:      name,
		Uuid:      nodeUUID,
		Host:      host,
		Status:    "UNKNOWN",
		FailCount: 0,
		LastSeen:  sql.NullString{},
		CreatedAt: nowRFC3339(),
	})
	if err != nil {
		return Node{}, err
	}
	return toNode(n), nil
}

func (s *Store) GetNodeByID(ctx context.Context, id string) (Node, error) {
	n, err := s.q.GetNodeByID(ctx, id)
	if err != nil {
		return Node{}, mapErr(err)
	}
	return toNode(n), nil
}

func (s *Store) GetNodeByName(ctx context.Context, name string) (Node, error) {
	n, err := s.q.GetNodeByName(ctx, name)
	if err != nil {
		return Node{}, mapErr(err)
	}
	return toNode(n), nil
}

func (s *Store) GetNodeByNameOrUUID(ctx context.Context, name, nodeUUID string) (Node, error) {
	n, err := s.q.GetNodeByNameOrUUID(ctx, db.GetNodeByNameOrUUIDParams{Name: name, Uuid: nodeUUID})
	if err != nil {
		return Node{}, mapErr(err)
	}
	return toNode(n), nil
}

func (s *Store) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := s.q.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0, len(rows))
	for _, n := range rows {
		out = append(out, toNode(n))
	}
	return out, nil
}

func (s *Store) ListNodeIDs(ctx context.Context) ([]string, error) {
	return s.q.ListNodeIDs(ctx)
}

func (s *Store) UpdateNode(ctx context.Context, id, name, host string) error {
	return s.q.UpdateNode(ctx, db.UpdateNodeParams{Name: name, Host: host, ID: id})
}

func (s *Store) MarkNodeOnline(ctx context.Context, id, lastSeen string) error {
	return s.q.MarkNodeOnline(ctx, db.MarkNodeOnlineParams{
		LastSeen: sql.NullString{String: lastSeen, Valid: true},
		ID:       id,
	})
}

func (s *Store) SetNodeFailAndStatus(ctx context.Context, id string, failCount int64, status string) error {
	return s.q.SetNodeFailAndStatus(ctx, db.SetNodeFailAndStatusParams{
		FailCount: failCount,
		Status:    status,
		ID:        id,
	})
}

func (s *Store) MarkServicesDeadByNode(ctx context.Context, nodeID string) error {
	return s.q.MarkServicesDeadByNode(ctx, nodeID)
}

// mapErr converts sql.ErrNoRows into the package's ErrNotFound sentinel.
func mapErr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

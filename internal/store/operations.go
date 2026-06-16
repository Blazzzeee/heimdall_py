package store

import (
	"context"
	"database/sql"

	"github.com/Blazzzeee/heimdall_py/internal/db"
	"github.com/google/uuid"
)

// CreateOperationInput holds the fields for inserting an operation. ID and
// Status default to a fresh UUID and "pending" respectively when empty.
type CreateOperationInput struct {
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
}

// CreateOperation inserts a new operation row.
func (s *Store) CreateOperation(ctx context.Context, in CreateOperationInput) (Operation, error) {
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	status := in.Status
	if status == "" {
		status = "pending"
	}
	row, err := s.q.CreateOperation(ctx, db.CreateOperationParams{
		ID:            id,
		ServiceID:     nz(in.ServiceID),
		Type:          in.Type,
		Status:        status,
		ServiceName:   nz(in.ServiceName),
		Version:       nz(in.Version),
		TargetVersion: nz(in.TargetVersion),
		Message:       nz(in.Message),
		Error:         nz(in.Error),
		Metadata:      metadataToJSON(in.Metadata),
		TriggeredBy:   nz(in.TriggeredBy),
		StartedAt:     nz(in.StartedAt),
		FinishedAt:    nz(in.FinishedAt),
		CreatedAt:     nowRFC3339(),
	})
	if err != nil {
		return Operation{}, err
	}
	return toOperation(row), nil
}

func (s *Store) GetOperationByID(ctx context.Context, id string) (Operation, error) {
	row, err := s.q.GetOperationByID(ctx, id)
	if err != nil {
		return Operation{}, mapErr(err)
	}
	return toOperation(row), nil
}

func (s *Store) ListOperations(ctx context.Context, limit int64) ([]Operation, error) {
	rows, err := s.q.ListOperations(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Operation, 0, len(rows))
	for _, row := range rows {
		out = append(out, toOperation(row))
	}
	return out, nil
}

func (s *Store) CountOperations(ctx context.Context) (int64, error) {
	return s.q.CountOperations(ctx)
}

// MarkOperation updates an operation's status/message/error. finished_at is set
// to now when the status is terminal (success/failed), mirroring the Python
// _mark helper. Non-terminal marks leave finished_at NULL.
func (s *Store) MarkOperation(ctx context.Context, id, status, message string, errStr *string) error {
	var finishedAt sql.NullString
	if status == "success" || status == "failed" {
		finishedAt = sql.NullString{String: nowRFC3339(), Valid: true}
	}
	return s.q.MarkOperation(ctx, db.MarkOperationParams{
		Status:     status,
		Message:    sql.NullString{String: message, Valid: true},
		Error:      nz(errStr),
		FinishedAt: finishedAt,
		ID:         id,
	})
}

// SupersedePendingOps fails any pending/running operations for serviceName.
func (s *Store) SupersedePendingOps(ctx context.Context, serviceName string) error {
	return s.q.SupersedePendingOps(ctx, db.SupersedePendingOpsParams{
		FinishedAt:  sql.NullString{String: nowRFC3339(), Valid: true},
		ServiceName: sql.NullString{String: serviceName, Valid: true},
	})
}

func (s *Store) FindRunningOpByServiceID(ctx context.Context, serviceID string) (Operation, error) {
	row, err := s.q.FindRunningOpByServiceID(ctx, sql.NullString{String: serviceID, Valid: true})
	if err != nil {
		return Operation{}, mapErr(err)
	}
	return toOperation(row), nil
}

func (s *Store) FindRunningOpByServiceName(ctx context.Context, serviceName string) (Operation, error) {
	row, err := s.q.FindRunningOpByServiceName(ctx, sql.NullString{String: serviceName, Valid: true})
	if err != nil {
		return Operation{}, mapErr(err)
	}
	return toOperation(row), nil
}

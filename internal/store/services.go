package store

import (
	"context"

	"github.com/Blazzzeee/heimdall_py/internal/db"
	"github.com/google/uuid"
)

// CreateServiceInput holds the fields for inserting a service instance.
type CreateServiceInput struct {
	NodeID         string
	Name           string
	ServiceUUID    string
	RepoURL        *string
	Flake          *string
	Commands       map[string]string
	HealthcheckURL *string
	TriggeredBy    *string
	Status         string // defaults to "idle" when empty
}

// CreateService inserts a new service instance.
func (s *Store) CreateService(ctx context.Context, in CreateServiceInput) (Service, error) {
	status := in.Status
	if status == "" {
		status = "idle"
	}
	row, err := s.q.CreateService(ctx, db.CreateServiceParams{
		ID:             uuid.NewString(),
		NodeID:         in.NodeID,
		Name:           in.Name,
		ServiceUuid:    in.ServiceUUID,
		RepoUrl:        nz(in.RepoURL),
		Flake:          nz(in.Flake),
		Commands:       commandsToJSON(in.Commands),
		HealthcheckUrl: nz(in.HealthcheckURL),
		TriggeredBy:    nz(in.TriggeredBy),
		Status:         status,
		CreatedAt:      nowRFC3339(),
	})
	if err != nil {
		return Service{}, err
	}
	return toService(row), nil
}

func (s *Store) GetServiceByNodeAndName(ctx context.Context, nodeID, name string) (Service, error) {
	row, err := s.q.GetServiceByNodeAndName(ctx, db.GetServiceByNodeAndNameParams{NodeID: nodeID, Name: name})
	if err != nil {
		return Service{}, mapErr(err)
	}
	return toService(row), nil
}

func (s *Store) GetServiceByName(ctx context.Context, name string) (Service, error) {
	row, err := s.q.GetServiceByName(ctx, name)
	if err != nil {
		return Service{}, mapErr(err)
	}
	return toService(row), nil
}

// GetServiceWithNodeByName returns the service plus its node's name and host.
func (s *Store) GetServiceWithNodeByName(ctx context.Context, name string) (Service, error) {
	row, err := s.q.GetServiceWithNodeByName(ctx, name)
	if err != nil {
		return Service{}, mapErr(err)
	}
	svc := Service{
		ID:             row.ID,
		NodeID:         row.NodeID,
		Name:           row.Name,
		ServiceUUID:    row.ServiceUuid,
		RepoURL:        ptr(row.RepoUrl),
		Flake:          ptr(row.Flake),
		Commands:       commandsFromJSON(row.Commands),
		HealthcheckURL: ptr(row.HealthcheckUrl),
		TriggeredBy:    ptr(row.TriggeredBy),
		Status:         row.Status,
		CreatedAt:      row.CreatedAt,
		NodeName:       row.NodeName,
		NodeHost:       row.NodeHost,
	}
	return svc, nil
}

// ListServicesWithNode returns all services joined with their node's name/host.
func (s *Store) ListServicesWithNode(ctx context.Context) ([]Service, error) {
	rows, err := s.q.ListServicesWithNode(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Service, 0, len(rows))
	for _, row := range rows {
		out = append(out, Service{
			ID:             row.ID,
			NodeID:         row.NodeID,
			Name:           row.Name,
			ServiceUUID:    row.ServiceUuid,
			RepoURL:        ptr(row.RepoUrl),
			Flake:          ptr(row.Flake),
			Commands:       commandsFromJSON(row.Commands),
			HealthcheckURL: ptr(row.HealthcheckUrl),
			TriggeredBy:    ptr(row.TriggeredBy),
			Status:         row.Status,
			CreatedAt:      row.CreatedAt,
			NodeName:       row.NodeName,
			NodeHost:       row.NodeHost,
		})
	}
	return out, nil
}

// UpdateServiceDeclare updates the declarable fields of a service in place.
func (s *Store) UpdateServiceDeclare(ctx context.Context, id string, repoURL, flake *string, commands map[string]string, healthcheckURL, triggeredBy *string) error {
	return s.q.UpdateServiceDeclare(ctx, db.UpdateServiceDeclareParams{
		RepoUrl:        nz(repoURL),
		Flake:          nz(flake),
		Commands:       commandsToJSON(commands),
		HealthcheckUrl: nz(healthcheckURL),
		TriggeredBy:    nz(triggeredBy),
		ID:             id,
	})
}

func (s *Store) SetServiceStatusByName(ctx context.Context, name, status string) error {
	return s.q.SetServiceStatusByName(ctx, db.SetServiceStatusByNameParams{Status: status, Name: name})
}

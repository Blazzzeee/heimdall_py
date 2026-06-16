-- Nodes ----------------------------------------------------------------------

-- name: CreateNode :one
INSERT INTO nodes (id, name, uuid, host, status, fail_count, last_seen, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetNodeByID :one
SELECT * FROM nodes WHERE id = ? LIMIT 1;

-- name: GetNodeByName :one
SELECT * FROM nodes WHERE name = ? LIMIT 1;

-- name: GetNodeByNameOrUUID :one
SELECT * FROM nodes WHERE name = ? OR uuid = ? LIMIT 1;

-- name: ListNodes :many
SELECT * FROM nodes ORDER BY created_at ASC;

-- name: ListNodeIDs :many
SELECT id FROM nodes;

-- name: UpdateNode :exec
UPDATE nodes SET name = ?, host = ? WHERE id = ?;

-- name: MarkNodeOnline :exec
UPDATE nodes SET status = 'ONLINE', fail_count = 0, last_seen = ? WHERE id = ?;

-- name: SetNodeFailAndStatus :exec
UPDATE nodes SET fail_count = ?, status = ? WHERE id = ?;

-- Service instances -----------------------------------------------------------

-- name: CreateService :one
INSERT INTO service_instances (
    id, node_id, name, service_uuid, repo_url, flake,
    commands, healthcheck_url, triggered_by, status, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetServiceByNodeAndName :one
SELECT * FROM service_instances WHERE node_id = ? AND name = ? LIMIT 1;

-- name: GetServiceByName :one
SELECT * FROM service_instances WHERE name = ? ORDER BY created_at ASC LIMIT 1;

-- name: GetServiceWithNodeByName :one
SELECT
    s.id, s.node_id, s.name, s.service_uuid, s.repo_url, s.flake,
    s.commands, s.healthcheck_url, s.triggered_by, s.status, s.created_at,
    n.name AS node_name, n.host AS node_host
FROM service_instances s
JOIN nodes n ON s.node_id = n.id
WHERE s.name = ?
ORDER BY s.created_at ASC
LIMIT 1;

-- name: ListServicesWithNode :many
SELECT
    s.id, s.node_id, s.name, s.service_uuid, s.repo_url, s.flake,
    s.commands, s.healthcheck_url, s.triggered_by, s.status, s.created_at,
    n.name AS node_name, n.host AS node_host
FROM service_instances s
JOIN nodes n ON s.node_id = n.id
ORDER BY s.created_at ASC;

-- name: UpdateServiceDeclare :exec
UPDATE service_instances
SET repo_url = ?, flake = ?, commands = ?, healthcheck_url = ?, triggered_by = ?
WHERE id = ?;

-- name: SetServiceStatusByName :exec
UPDATE service_instances SET status = ? WHERE name = ?;

-- name: MarkServicesDeadByNode :exec
UPDATE service_instances SET status = 'dead' WHERE node_id = ?;

-- Operations ------------------------------------------------------------------

-- name: CreateOperation :one
INSERT INTO operations (
    id, service_id, type, status, service_name, version, target_version,
    message, error, metadata, triggered_by, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetOperationByID :one
SELECT * FROM operations WHERE id = ? LIMIT 1;

-- name: ListOperations :many
SELECT * FROM operations ORDER BY created_at DESC LIMIT ?;

-- name: CountOperations :one
SELECT COUNT(*) AS count FROM operations;

-- name: MarkOperation :exec
UPDATE operations SET status = ?, message = ?, error = ?, finished_at = ? WHERE id = ?;

-- name: SupersedePendingOps :exec
UPDATE operations
SET status = 'failed', message = 'Superseded by new deployment.', finished_at = ?
WHERE service_name = ? AND (status = 'pending' OR status = 'running');

-- name: FindRunningOpByServiceID :one
SELECT * FROM operations
WHERE status = 'running' AND service_id = ?
ORDER BY created_at DESC
LIMIT 1;

-- name: FindRunningOpByServiceName :one
SELECT * FROM operations
WHERE status = 'running' AND service_name = ?
ORDER BY created_at DESC
LIMIT 1;

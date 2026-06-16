package db

import _ "embed"

// Schema is the embedded DDL (schema.sql), executed at startup to create tables
// and indexes if they do not already exist. This file is hand-written and not
// touched by sqlc generation.
//
//go:embed schema.sql
var Schema string

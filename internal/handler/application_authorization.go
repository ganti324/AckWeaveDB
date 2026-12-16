// Copyright 2021 FerretDB Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/FerretDB/wire/wirebson"
	"github.com/jackc/pgx/v5"

	"github.com/FerretDB/FerretDB/v2/internal/mongoerrors"
)

// authorizeApplication enforces the single-database policy for an authenticated request.
func (h *Handler) authorizeApplication(ctx context.Context, doc *wirebson.Document, username string, adminOnly bool) error {
	var admin, read, write bool

	err := h.p.WithConn(func(conn *pgx.Conn) error {
		return conn.QueryRow(
			ctx, `
			SELECT login.rolsuper,
				COALESCE(pg_catalog.pg_has_role(login.oid, reader.oid, 'MEMBER'), false),
				COALESCE(pg_catalog.pg_has_role(login.oid, writer.oid, 'MEMBER'), false)
			FROM pg_catalog.pg_roles AS login
			LEFT JOIN pg_catalog.pg_roles AS reader ON reader.rolname = 'parrotdb_app_read'
			LEFT JOIN pg_catalog.pg_roles AS writer ON writer.rolname = 'parrotdb_app_write'
			WHERE login.rolname::text = $1 AND login.rolcanlogin
		`, username,
		).Scan(&admin, &read, &write)
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	command := doc.Command()
	database, _ := doc.Get("$db").(string)

	if admin || (!adminOnly && applicationCommandAllowed(command, database == h.ApplicationDatabase, read, write)) {
		return nil
	}

	h.L.WarnContext(ctx, "Application command denied",
		slog.String("username", username), slog.String("command", command), slog.String("database", database),
	)

	return mongoerrors.New(mongoerrors.ErrUnauthorized, fmt.Sprintf("Command %s is not authorized", command))
}

// applicationCommandAllowed admits only operations with an explicit authorization rule.
func applicationCommandAllowed(command string, applicationDatabase, read, write bool) bool {
	if !read && !write {
		return false
	}

	switch command {
	case "startSession", "endSessions":
		return true
	case "find", "count", "distinct", "getMore", "killCursors", "listCollections", "listIndexes":
		return applicationDatabase
	case "insert", "update", "delete", "findAndModify", "findandmodify":
		return applicationDatabase && write
	default:
		return false
	}
}

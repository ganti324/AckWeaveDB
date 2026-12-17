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

package documentdb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AlekSi/lazyerrors"
	"github.com/jackc/pgx/v5"

	"github.com/FerretDB/FerretDB/v2/internal/documentdb/documentdb_api"
	"github.com/FerretDB/FerretDB/v2/internal/mongoerrors"
)

const collectionDurabilityTable = "public.parrotdb_collection_durability"

// Durability represents a PostgreSQL write acknowledgment policy for a collection.
type Durability string

const (
	// DurabilityLocal acknowledges after the primary flushes its WAL.
	DurabilityLocal Durability = "local"

	// DurabilityQuorum acknowledges after a configured synchronous standby applies the WAL.
	DurabilityQuorum Durability = "quorum"
)

// CreateCollection creates a collection and its optional write policy atomically.
func (p *Pool) CreateCollection(ctx context.Context, database, collection string, durability Durability) error {
	return p.WithConn(func(conn *pgx.Conn) error {
		if durability == "" {
			_, err := documentdb_api.CreateCollection(ctx, conn, p.l, database, collection)
			return err
		}

		setting, ok := synchronousCommitSetting(durability)
		if !ok {
			return fmt.Errorf("unsupported collection durability %q", durability)
		}

		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			created, err := documentdb_api.CreateCollection(ctx, tx.Conn(), p.l, database, collection)
			if err != nil {
				return err
			}

			if !created {
				existing, lookupErr := p.collectionDurability(ctx, tx.Conn(), database, collection)
				if lookupErr != nil {
					return lookupErr
				}

				if existing != durability {
					return mongoerrors.New(mongoerrors.ErrNamespaceExists, "Collection already has a different durability policy")
				}

				return nil
			}

			if _, err = tx.Exec(ctx, "SET LOCAL synchronous_commit TO '"+setting+"'"); err != nil {
				return err
			}

			if !p.durabilityTableExists.Load() {
				if err = createDurabilityTable(ctx, tx); err != nil {
					return err
				}
			}

			_, err = tx.Exec(
				ctx,
				`
				INSERT INTO `+collectionDurabilityTable+` (database_name, collection_name, durability)
				VALUES ($1, $2, $3)
				`,
				database,
				collection,
				durability,
			)

			return err
		})

		if err == nil {
			p.durabilityTableExists.Store(true)
		}

		return err
	})
}

// createDurabilityTable serializes creation across pools before publishing the table.
func createDurabilityTable(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", collectionDurabilityTable); err != nil {
		return err
	}

	exists, err := collectionDurabilityTableExists(ctx, tx.Conn())
	if err != nil || exists {
		return err
	}

	_, err = tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS `+collectionDurabilityTable+` (
			database_name text NOT NULL,
			collection_name text NOT NULL,
			durability text NOT NULL CHECK (durability IN ('local', 'quorum')),
			PRIMARY KEY (database_name, collection_name)
		)
	`)

	return err
}

// DropCollection drops a collection and removes its policy atomically.
func (p *Pool) DropCollection(ctx context.Context, database, collection string) (bool, error) {
	var dropped bool

	err := p.withDurabilityTx(ctx, func(tx pgx.Tx) error {
		var err error

		dropped, err = documentdb_api.DropCollection(ctx, tx.Conn(), p.l, database, collection, nil, nil, false)
		if err != nil {
			return err
		}

		return deleteDurability(ctx, tx, database, collection)
	})

	return dropped, err
}

// DropDatabase drops a database and removes its policies atomically.
func (p *Pool) DropDatabase(ctx context.Context, database string) error {
	return p.withDurabilityTx(ctx, func(tx pgx.Tx) error {
		if err := documentdb_api.DropDatabase(ctx, tx.Conn(), p.l, database, nil); err != nil {
			return err
		}

		return deleteDurability(ctx, tx, database, "")
	})
}

// RenameCollection renames a collection and moves its policy atomically.
func (p *Pool) RenameCollection(ctx context.Context, database, source, target string, dropTarget bool) error {
	return p.withDurabilityTx(ctx, func(tx pgx.Tx) error {
		if err := documentdb_api.RenameCollection(ctx, tx.Conn(), p.l, database, source, target, dropTarget); err != nil {
			return err
		}

		exists, err := collectionDurabilityTableExists(ctx, tx.Conn())
		if err != nil || !exists {
			return err
		}

		if err = deleteDurabilityRows(ctx, tx, database, target); err != nil {
			return err
		}

		_, err = tx.Exec(
			ctx,
			`
			UPDATE `+collectionDurabilityTable+`
			SET collection_name = $3
			WHERE database_name = $1 AND collection_name = $2
			`,
			database,
			source,
			target,
		)

		return err
	})
}

func (p *Pool) withDurabilityTx(ctx context.Context, f func(pgx.Tx) error) error {
	return p.WithConn(func(conn *pgx.Conn) error {
		return pgx.BeginFunc(ctx, conn, f)
	})
}

func deleteDurability(ctx context.Context, tx pgx.Tx, database, collection string) error {
	exists, err := collectionDurabilityTableExists(ctx, tx.Conn())
	if err != nil || !exists {
		return err
	}

	return deleteDurabilityRows(ctx, tx, database, collection)
}

func deleteDurabilityRows(ctx context.Context, tx pgx.Tx, database, collection string) error {
	_, err := tx.Exec(
		ctx, `
		DELETE FROM `+collectionDurabilityTable+`
		WHERE database_name = $1 AND ($2 = '' OR collection_name = $2)
		`, database, collection,
	)

	return err
}

// WithCollectionWrite applies the collection's policy for one write and restores the session setting.
func (p *Pool) WithCollectionWrite(
	ctx context.Context,
	database, collection string,
	writeConcern *Durability,
	f func(*pgx.Conn) error,
) error {
	return p.WithConn(func(conn *pgx.Conn) (err error) {
		var durability Durability
		if writeConcern != nil {
			durability = *writeConcern
		} else {
			durability, err = p.collectionDurability(ctx, conn, database, collection)
			if err != nil {
				return err
			}
		}

		if durability == "" {
			return f(conn)
		}

		setting, ok := synchronousCommitSetting(durability)
		if !ok {
			return fmt.Errorf("unknown stored collection durability %q", durability)
		}

		if durability == DurabilityQuorum {
			var synchronousStandbys string
			if queryErr := conn.QueryRow(ctx, `
				SELECT current_setting('synchronous_standby_names')
			`).Scan(&synchronousStandbys); queryErr != nil {
				return lazyerrors.Error(queryErr)
			}

			if strings.TrimSpace(synchronousStandbys) == "" {
				return fmt.Errorf("quorum durability requires PostgreSQL synchronous_standby_names to be configured")
			}
		}

		return p.withSynchronousCommit(ctx, conn, setting, func() error {
			return f(conn)
		})
	})
}

func synchronousCommitSetting(durability Durability) (string, bool) {
	switch durability {
	case DurabilityLocal:
		return "local", true
	case DurabilityQuorum:
		return "remote_apply", true
	default:
		return "", false
	}
}

func (p *Pool) withSynchronousCommit(ctx context.Context, conn *pgx.Conn, setting string, f func() error) (err error) {
	if _, err = conn.Exec(ctx, `SET synchronous_commit TO '`+setting+`'`); err != nil {
		setErr := err
		resetErr := resetSynchronousCommit(conn)

		return errors.Join(setErr, resetErr)
	}

	defer func() {
		panicValue := recover()

		resetErr := resetSynchronousCommit(conn)
		if resetErr != nil {
			err = errors.Join(err, fmt.Errorf("reset PostgreSQL synchronous_commit: %w", resetErr))

			if panicValue != nil {
				p.l.ErrorContext(ctx, "Failed to reset PostgreSQL synchronous_commit after panic", "error", resetErr)
			}
		}

		if panicValue != nil {
			panic(panicValue)
		}
	}()

	return f()
}

func (p *Pool) collectionDurability(ctx context.Context, conn *pgx.Conn, database, collection string) (Durability, error) {
	if !p.durabilityTableExists.Load() {
		exists, err := collectionDurabilityTableExists(ctx, conn)
		if err != nil {
			return "", lazyerrors.Error(err)
		}

		if !exists {
			return "", nil
		}

		p.durabilityTableExists.Store(true)
	}

	var durability Durability

	err := conn.QueryRow(
		ctx,
		`
		SELECT durability
		FROM `+collectionDurabilityTable+`
		WHERE database_name = $1 AND collection_name = $2
		`,
		database,
		collection,
	).Scan(&durability)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", lazyerrors.Error(err)
	}

	return durability, nil
}

func collectionDurabilityTableExists(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var exists bool
	err := conn.QueryRow(ctx, `SELECT to_regclass('`+collectionDurabilityTable+`') IS NOT NULL`).Scan(&exists)

	return exists, err
}

func resetSynchronousCommit(conn *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := conn.Exec(ctx, "RESET synchronous_commit")

	return err
}

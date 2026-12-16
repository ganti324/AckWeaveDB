# ParrotDB replication lab

Run from the repository root with Go 1.25+, Docker Compose v2 and `openssl`:

```sh
bash lab/replication/run.sh
```

The script starts a disposable PostgreSQL 17 + DocumentDB primary and two physical streaming standbys.
It uses random loopback ports and throwaway credentials, and removes its containers and volumes on exit.
The Go test starts one embedded ParrotDB server and uses a MongoDB driver to create collections with
different durability policies:

| Collection policy | PostgreSQL setting | Acknowledgment rule |
|---|---|---|
| `durability: "local"` | `synchronous_commit=local` | The primary flushes its WAL; it does not wait for a standby. |
| `durability: "quorum"` | `synchronous_commit=remote_apply` | The primary waits for PostgreSQL's configured synchronous standby policy to apply the commit. |

For example, `db.RunCommand(ctx, bson.D{{"create", "orders"}, {"durability", "quorum"}})` creates a
collection with remote-apply acknowledgments. The first such collection creates
`public.parrotdb_collection_durability` in PostgreSQL; the configured PostgreSQL role needs permission
to create a table in `public`. Other ParrotDB instances sharing the PostgreSQL database need
permission to read and update this table. The metadata follows collection rename and is removed on
collection or database drop. Policies are set at collection creation; changing them later is not yet
supported.

The policy is applied to MongoDB insert, update, delete, and find-and-modify commands. The test also
checks that the PostgreSQL session setting is reset by reusing a single connection, rejects an unknown
policy, and verifies that the metadata follows a collection rename and is deleted when the collection is
dropped. It reports median insert latency with both standbys healthy. It then stops one standby and
verifies that quorum writes still succeed through the other. With both standby containers stopped, the
default and local policies acknowledge writes while a quorum write reaches PostgreSQL's `SyncRep` wait.
Restarting one standby lets the pending quorum write complete after it rejoins.

The trade-off is availability versus the guarantee at acknowledgment time. A local acknowledgment
does not guarantee that the write survived on a standby if the primary is lost. A quorum write can
wait if neither standby can apply it; a client timeout does not establish that the write rolled back.
The latency numbers are illustrative, not production benchmarks.

This uses [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION)
already available underneath FerretDB. It does not implement MongoDB `writeConcern`, apply policy to
aggregation `$out`/`$merge` stages, provide automatic primary failover or sharding, or introduce a
custom consensus/transaction protocol. If no synchronous standbys are configured, `quorum` does not
add a remote acknowledgment. The latency numbers are illustrative, not production benchmarks.

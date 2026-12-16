# ParrotDB replication lab

Run from the repository root with Go 1.26.12+, Docker Compose v2 and `openssl`:

```sh
bash lab/replication/run.sh
```

The script starts a disposable PostgreSQL 17 + DocumentDB primary and two physical streaming standbys.
It uses random loopback ports and throwaway credentials, and removes its containers and volumes on exit.
The Go test starts one embedded ParrotDB server and uses a MongoDB driver to create collections with
different durability policies:

| Collection policy      | PostgreSQL setting                | Acknowledgment rule                                                                           |
| ---------------------- | --------------------------------- | --------------------------------------------------------------------------------------------- |
| `durability: "local"`  | `synchronous_commit=local`        | The primary flushes its WAL; it does not wait for a standby.                                  |
| `durability: "quorum"` | `synchronous_commit=remote_apply` | The primary waits for PostgreSQL's configured synchronous standby policy to apply the commit. |

For example, `db.RunCommand(ctx, bson.D{{"create", "orders"}, {"durability", "quorum"}})` creates a
collection with remote-apply acknowledgments. The first such collection creates
`public.parrotdb_collection_durability` in PostgreSQL; the configured PostgreSQL role needs permission
to create a table in `public`. Other ParrotDB instances sharing the PostgreSQL database need
permission to read and update this table. The metadata follows collection rename and is removed on
collection or database drop. Policies are set at collection creation; changing them later is not yet
supported.

The collection policy is applied to MongoDB insert, update, delete, and find-and-modify commands.
These commands also honor `writeConcern.w` values `1` and `"majority"`: explicit `w: 1` overrides a
quorum collection policy, while `"majority"` overrides the default policy and waits for a configured
synchronous standby to apply the commit. Unsupported options such as `j` and `wtimeoutMS`, and
unacknowledged `w: 0`, are rejected.

The test reuses one PostgreSQL connection to check that session settings are reset, rejects unknown
policies, and verifies that metadata follows collection rename and is removed on drop. It stops one
standby and verifies a quorum write can proceed through the other. With both standbys stopped, local
and `w: 1` writes succeed while an explicit majority write reaches PostgreSQL's `SyncRep` wait.
Restarting one standby lets that pending write complete.

The script also runs `BenchmarkWritePolicies`, a concurrent insert benchmark that reports Go benchmark
throughput, latency, and allocations for local and quorum policies while both standbys are healthy.
Results are machine- and configuration-specific; this is a reproducible lab benchmark, not a
production performance claim.

The replication test also exercises a physical backup and restore.
It runs `pg_basebackup` into a separate Docker volume, validates the backup with `pg_verifybackup`,
stops the original primary and standbys, starts PostgreSQL from the backup, and verifies both a stored
document and its collection durability metadata through ParrotDB.
It then restarts the original lab cluster so the benchmark can run.
This validates a local recovery path only: the backup volume is on the same Docker host and is deleted
when the lab exits.
Production deployments need independent, off-host backup storage, retention and access controls, and
regularly rehearsed restores.
See the PostgreSQL documentation for
[`pg_basebackup`](https://www.postgresql.org/docs/17/app-pgbasebackup.html) and
[`pg_verifybackup`](https://www.postgresql.org/docs/17/app-pgverifybackup.html).

The trade-off is availability versus the guarantee at acknowledgment time. A local acknowledgment
does not guarantee that the write survived on a standby if the primary is lost. A quorum write can
wait if neither standby can apply it; a client timeout does not establish that the write rolled back.
The latency numbers are illustrative, not production benchmarks.

This uses [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION)
already available underneath FerretDB. The mapping of MongoDB `w: "majority"` to PostgreSQL remote
apply depends on the operator configuring synchronous standbys to match the desired failure model;
ParrotDB does not model MongoDB voting members. It does not apply policies to aggregation `$out`/`$merge`
stages or provide automatic primary failover, sharding, or a custom consensus/transaction protocol.

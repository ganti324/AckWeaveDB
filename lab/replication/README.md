# ParrotDB replication lab

Run from the repository root with Go 1.25+, Docker Compose v2 and `openssl`:

```sh
bash lab/replication/run.sh
```

The script starts a disposable PostgreSQL 17 + DocumentDB primary and two physical streaming standbys.
It uses random loopback ports and throwaway credentials, and removes its containers and volumes on exit.
The Go test starts two embedded FerretDB listeners and sends real inserts using a MongoDB driver.
The test declares two collection policies in a small application-side routing map. The listeners write
to different collections on the same primary, using different PostgreSQL session settings:

| Collection policy | PostgreSQL setting | Acknowledgment rule |
|---|---|---|
| `local_writes` | `synchronous_commit=local` | The primary flushes its WAL; it does not wait for a standby. |
| `quorum_writes` | `synchronous_commit=remote_apply` and `synchronous_standby_names=ANY 1 (replica_a, replica_b)` | The primary flushes its WAL and waits for either standby to replay the commit. |

The test reports median insert latency with both standbys healthy. It then stops one standby container
and verifies that quorum writes still succeed through the other. With both standby containers stopped,
a local write succeeds while a quorum write reaches PostgreSQL's `SyncRep` wait. Restarting one standby
lets the pending quorum write complete after it rejoins.

This demonstrates collection-based policy selection only in the application-side test router: it
chooses which FerretDB listener to use for each collection. FerretDB itself does not yet read or enforce
per-collection policy metadata, nor does the MongoDB client transparently route collections this way.
The policy applies to all writes through each listener, and is not a MongoDB `writeConcern` feature.

The trade-off is availability versus the guarantee at acknowledgment time. A local acknowledgment
does not guarantee that the write survived on a standby if the primary is lost. A quorum write can
wait if neither standby can apply it; a client timeout does not establish that the write rolled back.
The latency numbers are illustrative, not production benchmarks.

This uses [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION)
already available underneath FerretDB. This test does not implement native collection metadata,
MongoDB `writeConcern`, automatic primary failover, sharding, or a custom consensus/transaction
protocol. Next, the application-side router could become a server-side policy registry, with policy
metadata stored durably and validated for every write path.

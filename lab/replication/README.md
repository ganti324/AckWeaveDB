# ParrotDB replication lab

Run from the repository root with Go 1.25+, Docker Compose v2 and `openssl`:

```sh
bash lab/replication/run.sh
```

The script starts a disposable PostgreSQL 17 + DocumentDB primary and two physical streaming standbys.
It uses random loopback ports and throwaway credentials, and removes its containers and volumes on exit.
The Go test starts two embedded FerretDB listeners and sends real inserts using a MongoDB driver.
Both listeners write to the same collection on the same primary, with different PostgreSQL session settings:

| Policy | PostgreSQL setting | Acknowledgment rule |
|---|---|---|
| Local (`async` replication) | `synchronous_commit=local` | The primary flushes its WAL; it does not wait for a standby. |
| Quorum | `synchronous_commit=remote_apply` and `synchronous_standby_names=ANY 1 (replica_a, replica_b)` | The primary flushes its WAL and waits for either standby to replay the commit. |

The test reports median insert latency with both standbys healthy. It then pauses replay on one standby
and verifies that quorum writes still succeed. With both paused, a local write succeeds while a
quorum write reaches PostgreSQL's `SyncRep` wait. Resuming replay on either standby lets the pending
quorum write complete. Pausing replay is deliberate: it tests `remote_apply` without claiming to
simulate a primary crash, a network partition, or failover.

The trade-off is availability versus the guarantee at acknowledgment time. A local acknowledgment
does not guarantee that the write survived on a standby if the primary is lost. A quorum write can
wait if neither standby can apply it; a client timeout does not establish that the write rolled back.
The latency numbers are illustrative, not production benchmarks.

This uses [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION)
already available underneath FerretDB. The policy is selected per listener in this lab, not per
collection or via MongoDB `writeConcern`. There is no custom consensus, failover, sharding, or
distributed transaction protocol. A possible next experiment is to test explicit workload policies and
measure p99 latency and recovery behavior under controlled replica failures.

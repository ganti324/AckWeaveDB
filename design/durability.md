# AckWeaveDB write durability design

AckWeaveDB is an independent experimental project built from FerretDB.
This note describes the write-acknowledgment behavior added by AckWeaveDB; replication itself is provided by PostgreSQL.

## Contract

Collections may be created with a fixed `durability` policy.
The policy is stored in PostgreSQL metadata and is applied to supported writes.
Collections created without a policy keep the backend's normal behavior.

| Policy | PostgreSQL setting | Acknowledgment means |
| --- | --- | --- |
| `local` | `synchronous_commit=local` | The primary flushed the transaction's WAL. No standby acknowledgment is required. |
| `quorum` | `synchronous_commit=remote_apply` | PostgreSQL's configured synchronous standby policy has applied the transaction. |

`writeConcern.w` values `1` and `"majority"` can override the collection policy for insert, update, delete,
and find-and-modify operations.
Here, `"majority"` maps to PostgreSQL synchronous remote apply; it does not implement MongoDB replica-set voting.

Policy metadata is created with the collection and follows collection rename and drop in PostgreSQL transactions.
Once set, a collection's policy cannot currently be changed.

## Failure behavior

`quorum` is not a request to silently try `local` if replication is unavailable.
AckWeaveDB rejects quorum writes when `synchronous_standby_names` is empty.
When that setting is present but no connected standby satisfies its policy, PostgreSQL can leave the write waiting
for synchronous replication; the write can proceed after a qualifying standby returns.

| Situation | `local` | `quorum` |
| --- | --- | --- |
| Primary and required synchronous standby are healthy | Acknowledged after primary WAL flush. | Acknowledged after the configured synchronous standby applies the write. |
| No qualifying standby is connected, but synchronous standbys are configured | Continues to acknowledge after primary WAL flush. | Waits for PostgreSQL's synchronous replication condition; it does not downgrade to `local`. |
| No synchronous standby policy is configured | Continues to acknowledge after primary WAL flush. | Rejected by AckWeaveDB with a configuration error. |

A client timeout or disconnect while a synchronous write is waiting does not prove that PostgreSQL rolled it back.
Applications must treat that outcome as unknown and reconcile it using their own operation identifiers or reads.

## Scope and limits

- The guarantee depends on the PostgreSQL replication configuration and which standbys it considers synchronous.
- `local` does not mean that a write has reached a standby or will survive loss of the primary.
- Collection policies are fixed at creation; administrative renames and drops should be performed with application writes paused.
- The policy does not cover aggregation `$out` or `$merge`.
- AckWeaveDB does not provide automatic primary failover, sharding, or a separate consensus protocol.

## Reproducible evidence

Run `bash lab/replication/run.sh` from the repository root.
The disposable lab starts a primary and two physical standbys, checks that a quorum write continues with one standby,
and verifies that `local` writes continue when both standbys stop.
It also observes an explicit `writeConcern.w: "majority"` operation waiting in PostgreSQL's `SyncRep` state,
then verifies that it completes after a standby rejoins.
The lab's [README](../lab/replication/README.md) documents its other checks and the limits of its benchmark.

These are reproducible behavior checks in a disposable environment, not production qualification or a comparison
against another database.

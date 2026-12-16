# ParrotDB failover lab

Run from the repository root with Go 1.26.12+, Docker Compose v2 and `openssl`:

```sh
bash lab/failover/run.sh
```

The script builds a disposable PostgreSQL 17 + DocumentDB image with Patroni 4.0.6, then starts
three etcd nodes and HAProxy. It uses random loopback ports and throwaway credentials, and removes
the containers and volumes on exit.
HAProxy is pulled by digest from the Docker Official Images mirror on Amazon ECR Public.

The integration test writes a document using `writeConcern: { w: "majority" }`, waits until Patroni
reports a streaming synchronous standby, then force-stops the elected primary. It verifies that a
standby is promoted, the acknowledged document remains readable through the same ParrotDB process,
new writes work after reconnection, and the former primary rejoins as a streaming standby.

Next, the test disconnects the active primary from the etcd network while leaving its database
network connected. It checks the isolated primary directly, without HAProxy, to verify PostgreSQL
has stopped or entered recovery when the replacement takes over. The replacement accepts a
majority write before the partition heals, and the isolated node then rejoins as a standby.

The test then stops two of the three etcd members to remove the coordination quorum.
It checks each PostgreSQL node directly to confirm it is stopped or in recovery, and checks that
ParrotDB cannot acknowledge even a local write.
When quorum returns, the test verifies that the previously acknowledged document is still present,
the write attempted during the outage is absent, and a new majority write succeeds.

This demonstrates external primary management; failover is not implemented inside ParrotDB.
The lab disables Patroni's watchdog because its Docker containers do not have a watchdog device.
That removes an important fencing safeguard, so this topology and its test result are not a
production deployment recommendation. This partition drill tests Patroni's own demotion, not
hardware or infrastructure fencing if Patroni cannot run. Production systems need fencing, security, monitoring,
backup/recovery, and failover policies designed for their environment.

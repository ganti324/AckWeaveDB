FROM ghcr.io/ferretdb/postgres-documentdb:17-0.107.0-ferretdb-2.7.0@sha256:2386795ec2aa7ae559304361979f1dc5708d383ee9020ae63dadc2940dfe58f7

USER root

RUN apt-get update \
    && apt-get install -y --no-install-recommends python3-pip \
    && python3 -m pip install --break-system-packages --no-cache-dir 'patroni[etcd3]==4.0.6' \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

COPY patroni.yml /etc/patroni.yml
COPY post-bootstrap.sh /usr/local/bin/ackweavedb-post-bootstrap
COPY entrypoint.sh /usr/local/bin/ackweavedb-patroni-entrypoint

RUN chmod 0755 /usr/local/bin/ackweavedb-post-bootstrap /usr/local/bin/ackweavedb-patroni-entrypoint

ENTRYPOINT ["/usr/local/bin/ackweavedb-patroni-entrypoint"]
CMD ["/etc/patroni.yml"]

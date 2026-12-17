FROM ghcr.io/ferretdb/postgres-documentdb:17-0.107.0-ferretdb-2.7.0@sha256:2386795ec2aa7ae559304361979f1dc5708d383ee9020ae63dadc2940dfe58f7

RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        postgresql-17=17.12-1.pgdg12+1 \
        postgresql-client-17=17.12-1.pgdg12+1 \
        postgresql-server-dev-17=17.12-1.pgdg12+1 \
    && rm -rf /var/lib/apt/lists/*

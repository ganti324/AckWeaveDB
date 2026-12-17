FROM docker.io/library/golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS gosu-build

RUN CGO_ENABLED=0 GOBIN=/out go install -trimpath github.com/tianon/gosu@v0.0.0-20261025094355-29b939aa5bd4

FROM ghcr.io/ferretdb/postgres-documentdb:17-0.107.0-ferretdb-2.7.0@sha256:2386795ec2aa7ae559304361979f1dc5708d383ee9020ae63dadc2940dfe58f7

# Apply Debian updates without changing the PostgreSQL extension packages from PGDG.
RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y \
        -o Dir::Etc::sourcelist=/etc/apt/sources.list.d/debian.sources \
        -o Dir::Etc::sourceparts=- \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        postgresql-17=17.12-1.pgdg12+1 \
        postgresql-client-17=17.12-1.pgdg12+1 \
        postgresql-server-dev-17=17.12-1.pgdg12+1 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=gosu-build /out/gosu /usr/local/bin/gosu

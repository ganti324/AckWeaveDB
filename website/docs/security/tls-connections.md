---
sidebar_position: 2
description: Learn to secure connections using TLS
---

# TLS connections

It is possible to encrypt connections between FerretDB and clients by using TLS.
All you need to do is to start the server with the following flags or environment variables:

- `--listen-tls` / `FERRETDB_LISTEN_TLS` specifies the TCP hostname and port
  that will be used for listening for incoming TLS connections.
  If empty, TLS listener is disabled;
- `--listen-tls-cert-file` / `FERRETDB_LISTEN_TLS_CERT_FILE` specifies the PEM encoded, TLS certificate file
  that will be presented to clients;
- `--listen-tls-key-file` / `FERRETDB_LISTEN_TLS_KEY_FILE` specifies the TLS private key file
  that will be used to decrypt communications;
- `--listen-tls-ca-file` / `FERRETDB_LISTEN_TLS_CA_FILE` specifies the root CA certificate file
  that will be used to verify client certificates.

Then use `tls` query parameters in MongoDB URI for the client.
You may also need to set `tlsCAFile` parameter if the system-wide certificate authority did not issue the server's certificate.
See documentation for your client or driver for more details.
Example: `mongodb://ferretdb:27018/?tls=true&tlsCAFile=companyRootCA.pem`.

## Require verified TLS

For the standalone AckWeaveDB server, enable `--require-secure-transport` to reject unsafe transport settings at startup.
Enabling `--listen-tls` alone does not disable the default plaintext TCP listener.

```sh
ferretdb --require-secure-transport --listen-addr=- --listen-tls=:27018 \
  --listen-tls-cert-file=/etc/certs/server-cert.pem --listen-tls-key-file=/etc/certs/server-key.pem \
  --postgresql-url-file=/run/secrets/postgresql-url
```

In the URL file, specify `sslmode=verify-full` and, for a private CA, `sslrootcert` pointing to its certificate.
The PostgreSQL hostname must match its certificate, including when a fallback host is used.
The guard requires authentication and normal operation mode.
It rejects the plaintext TCP, Unix socket, Data API, MCP, and proxy listeners.
The HTTP debug listener must be disabled or bound to a loopback IP.
Set `--listen-tls-ca-file` as well if clients must present a certificate trusted by a separate client CA.

For the embedded API, set `RequireSecureTransport`, `Auth`, and the TLS listener fields in `ferretdb.Config`.
Leave `ListenAddr` empty so no plaintext TCP listener is opened.
`MongoDBURI()` returns the TLS listener address with `tls=true`.

```go
f, err := ferretdb.New(&ferretdb.Config{
  PostgreSQLURL:          "postgres://user:password@postgres.example:5432/postgres?sslmode=verify-full&sslrootcert=/etc/certs/postgres-ca.pem",
  StateDir:               "/var/lib/parrotdb",
  Auth:                   true,
  TLSAddr:                "127.0.0.1:27018",
  TLSCertFile:            "/etc/certs/server-cert.pem",
  TLSKeyFile:             "/etc/certs/server-key.pem",
  RequireSecureTransport: true,
})
```

## Setting up TLS connections

In the following examples, FerretDB uses TLS certificates to secure the connection.
The `ferretdb` server uses TLS server certificate file, TLS private key file and root CA certificate file.

```text
server-certs/
├── rootCA-cert.pem
├── server-cert.pem
└── server-key.pem
```

The client uses TLS client certificate file and root CA certificate file.

```text
client-certs/
├── client.pem
└── rootCA-cert.pem
```

### Setting up TLS via Docker

When using Docker to run `ferretdb` server, the `docker-compose.yml` below shows how to set up TLS connections.
The Docker host requires certificates `server-certs` directory,
and volume is mounted from `./server-certs` of Docker host to `/etc/certs` of Docker container.

```yaml
services:
  postgres:
    image: ghcr.io/ferretdb/postgres-documentdb:17
    environment:
      - POSTGRES_USER=username
      - POSTGRES_PASSWORD=password
      - POSTGRES_DB=postgres
    volumes:
      - ./data:/var/lib/postgresql/data

  ferretdb:
    image: ghcr.io/ferretdb/ferretdb:2
    restart: on-failure
    ports:
      - 27018:27018
    environment:
      - FERRETDB_POSTGRESQL_URL=postgres://username:password@postgres:5432/postgres
      - FERRETDB_LISTEN_ADDR=-
      - FERRETDB_LISTEN_TLS=:27018
      - FERRETDB_LISTEN_TLS_CERT_FILE=/etc/certs/server-cert.pem
      - FERRETDB_LISTEN_TLS_KEY_FILE=/etc/certs/server-key.pem
      - FERRETDB_LISTEN_TLS_CA_FILE=/etc/certs/rootCA-cert.pem
    volumes:
      - ./server-certs:/etc/certs

networks:
  default:
    name: ferretdb
```

To start `ferretdb`, run the following command:

```sh
docker compose up
```

In the following example, a client connects to MongoDB URI using TLS certificates as `username`.
It uses Docker volume to mount `./clients-certs` of Docker host to `/clients` Docker container.

Connect to `ferretdb` server using `mongosh` client:

```sh
docker run --rm -it \
  --network=ferretdb \
  --volume ./client-certs:/clients \
  --entrypoint=mongosh \
  mongo 'mongodb://username:password@host.docker.internal:27018/?tls=true&tlsCertificateKeyFile=/clients/client.pem&tlsCaFile=/clients/rootCA-cert.pem'
```

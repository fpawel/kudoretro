# Deployment and configuration

The container listens on HTTP port `8080` and HTTPS port `8443`. Compose publishes only `127.0.0.1:8080` by default, so it does not take host ports 80 or 443 and does not mount a certificate directory. The process runs as a non-root user.

## Docker Compose settings

Compose reads these values from `.env`:

| Variable | Default | Description |
| --- | --- | --- |
| `BASE_URL` | `http://localhost:8080` | Public URL used in links and email messages. Use `https://` with TLS. |
| `COOKIE_SECRET` | Required | Random secret of at least 32 bytes for session cookies. |
| `BACKUP_DIR` | `/data/backups` | Directory for SQLite backups in the data volume. |
| `TZ` | `UTC` | Time zone used to display dates. |
| `TLS_DOMAIN` | Empty | Comma-separated domain names for automatic Let's Encrypt certificates. |
| `ACME_EMAIL` | Empty | Optional contact address for Let's Encrypt. |
| `TLS_CERT_DIR` | `./certs` | Host directory mounted read-only when `docker-compose.tls-files.yml` is included. |
| `TLS_CERT_FILE` | Empty | Certificate file inside the container, for example `/certs/server.crt`. Set with `TLS_KEY_FILE`. |
| `TLS_KEY_FILE` | Empty | Private key paired with `TLS_CERT_FILE`. |
| `SMTP_HOST` | Empty | SMTP server host. Empty disables email delivery. |
| `SMTP_PORT` | Empty | SMTP port. Port `465` uses implicit TLS and `587` uses STARTTLS. |
| `SMTP_USER` | Empty | SMTP username. Set with `SMTP_PASSWORD`. |
| `SMTP_PASSWORD` | Empty | SMTP password. |
| `SMTP_FROM` | Empty | Sender address for account emails. |

Compose keeps `HTTP_ADDR=:8080`, `HTTPS_ADDR=:8443`, and `DATABASE_PATH=/data/kudoretro.db` fixed. They are not read from `.env`. Compose publishes HTTP at `127.0.0.1:8080` for a local browser or a proxy on the same host.
The default image is `ghcr.io/fpawel/kudoretro:latest`. Releases also publish version tags without `v`, such as `0.1.0` and `0.1`.

## TLS modes

Built-in TLS is explicit in Compose. Enable it by adding `docker-compose.tls.yml`; this publishes host ports 80 and 443. For Let's Encrypt, set `TLS_DOMAIN` in `.env`, set `BASE_URL` to the public HTTPS address, and run:

```sh
docker compose -f docker-compose.yml -f docker-compose.tls.yml up -d
```

Allow inbound TCP ports 80 and 443. The service handles ACME HTTP-01 on port 80 and TLS-ALPN-01 on port 443. Its ACME cache is stored beside the database in the data volume. Database backups do not include the cache; it can be recreated after restore.

For files issued by an internal CA or another certificate provider, put `server.crt` and `server.key` under `./certs`, set `TLS_CERT_FILE=/certs/server.crt`, `TLS_KEY_FILE=/certs/server.key`, and set `BASE_URL` to the public HTTPS address. Add the file mount as well as the TLS port mapping:

```sh
docker compose -f docker-compose.yml -f docker-compose.tls.yml -f docker-compose.tls-files.yml up -d
```

The certificate files must be readable by the container's non-root user. The server reloads them after `SIGHUP` or when their modification time changes.

### Existing VM with certificate files

The VM installation uses the `kudoretro-local` Compose project, a database volume named `kudoretro-local_kudoretro-data`, and certificate files in `/home/ubuntu/kudoretro-tls/server`. After the release image has been published, update the checkout at `/home/ubuntu/kudoretro` and run these commands to pull `latest` and replace only the app container:

```sh
cd /home/ubuntu/kudoretro
sudo env TLS_CERT_DIR=/home/ubuntu/kudoretro-tls/server docker compose -p kudoretro-local -f docker-compose.yml -f docker-compose.tls.yml -f docker-compose.tls-files.yml pull kudoretro
sudo env TLS_CERT_DIR=/home/ubuntu/kudoretro-tls/server docker compose -p kudoretro-local -f docker-compose.yml -f docker-compose.tls.yml -f docker-compose.tls-files.yml up -d --no-deps kudoretro
```

The current container binds host ports 8080 and 443. This config changes the plain HTTP listener to public port 80 and leaves port 8080 on loopback. Do not add `docker-compose.dev.yml` for this deployment. The TLS files override mounts the existing external certificate directory read-only. `-p kudoretro-local` keeps the existing database volume attached.

## HTTP behind a proxy

Leave `TLS_DOMAIN`, `TLS_CERT_FILE`, and `TLS_KEY_FILE` empty. Use the default Compose file, which exposes only `127.0.0.1:8080`, and set `BASE_URL` to the public HTTPS address. The proxy terminates TLS and forwards requests to `http://127.0.0.1:8080`.

A proxy that terminates TLS can read and change all requests, including passwords at sign-in, and can learn anonymity keys derived from those passwords. See [ADR 0002](adr/0002-anonymity-threat-model.md) and the [Privacy page](/privacy). For the stated anonymity model, the team should operate the TLS endpoint itself.

If the proxy must forward encrypted traffic without terminating TLS, use TCP passthrough. For nginx, the `stream` module can inspect SNI and pass the TLS connection through unchanged:

```nginx
stream {
    map $ssl_preread_server_name $retro_backend {
        retro.example.com 127.0.0.1:8443;
        default            127.0.0.1:8443;
    }

    server {
        listen 443;
        ssl_preread on;
        proxy_pass $retro_backend;
    }
}
```

Forward plain HTTP port 80 to the service's HTTP listener for ACME challenges and redirects:

```nginx
server {
    listen 80;
    server_name retro.example.com;
    location / {
        proxy_pass http://127.0.0.1:8080;
    }
}
```

With HAProxy, use TCP mode and do not configure a certificate on HAProxy:

```haproxy
frontend kudoretro_tls
    bind :443
    mode tcp
    default_backend kudoretro_tls

backend kudoretro_tls
    mode tcp
    server app 127.0.0.1:8443
```

In passthrough mode KudoRetro handles TLS, HSTS, and secure cookies. The proxy can see connection metadata such as the source address and SNI, but not decrypted HTTP requests.

## Binary configuration

The release binary reads these environment variables. `HTTP_ADDR`, `HTTPS_ADDR`, and `DATABASE_PATH` are fixed in the Compose configuration above but can be set for a direct binary run.

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP listener address. |
| `HTTPS_ADDR` | `:8443` | HTTPS listener address when TLS is enabled. |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file. |
| `BACKUP_DIR` | `/data/backups` | Directory for SQLite backups. |
| `COOKIE_SECRET` | Required | Random secret of at least 32 bytes for session cookies. |
| `BASE_URL` | Empty | Public URL used in links and email messages. |
| `TLS_DOMAIN` | Empty | Comma-separated domain names for automatic certificates. |
| `ACME_EMAIL` | Empty | Optional contact address for Let's Encrypt. |
| `TLS_CERT_FILE` | Empty | Certificate file. Set with `TLS_KEY_FILE`. |
| `TLS_KEY_FILE` | Empty | Private key paired with `TLS_CERT_FILE`. |
| `SMTP_HOST` | Empty | SMTP server host. Empty disables email delivery. |
| `SMTP_PORT` | Empty | SMTP port. Port `465` uses implicit TLS and `587` uses STARTTLS. |
| `SMTP_USER` | Empty | SMTP username. Set with `SMTP_PASSWORD`. |
| `SMTP_PASSWORD` | Empty | SMTP password. |
| `SMTP_FROM` | Empty | Sender address for account emails. |
| `TZ` | `UTC` | Time zone used to display dates. |

## Backups

KudoRetro creates a SQLite backup at startup when needed and checks daily. It keeps the 14 newest backups in `BACKUP_DIR`, which is `/data/backups` in Compose. Copy backups off the host. To restore, stop the service, replace the database with a backup, remove its `-wal` and `-shm` files, then start the service again. Read the [database upgrade guide](database-upgrades.md) before updating an existing installation.

## Development image

Compose uses the published image by default. To build from source, add the development override:

```sh
docker compose -f docker-compose.yml -f docker-compose.dev.yml --profile dev up -d --build
```

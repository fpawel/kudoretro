# Deployment and HTTPS

Each team can have one retrospective outside the `results` phase. When adding the partial unique index, startup checks existing data first. If a team has multiple unfinished retros, the migration stops and lists each team and its count without changing data. Back up the database, then finish the extra retrospectives through the app so reveal and vote cleanup run normally. Do not change their phases or delete their rows directly. Start the new version after every team has at most one unfinished retro.

The Docker image listens on unprivileged container ports `8080` for HTTP and `8443` for HTTPS. Compose publishes them as host ports `80` and `443` by default (`HTTP_PORT` and `HTTPS_PORT` can change the host ports). The process runs as a non-root user, so it does not bind privileged ports inside the container.

## Configuration

Docker Compose reads these values from `.env`. The address variables control listeners inside the container; the port variables control published host ports.

| Variable | Default | Description |
| --- | --- | --- |
| `BASE_URL` | `http://localhost` | Public URL used in links and email messages. Use `https://` when TLS is enabled. |
| `COOKIE_SECRET` | Required | Random secret of at least 32 bytes for session cookies. |
| `HTTP_ADDR` | `:8080` | HTTP listener inside the container. |
| `HTTPS_ADDR` | `:8443` | HTTPS listener inside the container. |
| `HTTP_PORT` | `80` | Host port published for HTTP. |
| `HTTPS_PORT` | `443` | Host port published for HTTPS. |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file inside the container. |
| `BACKUP_DIR` | `/data/backups` | Directory for SQLite backups. |
| `TZ` | `UTC` | Time zone used to display dates. |
| `TLS_DOMAIN` | Empty | Comma-separated domains for automatic Let's Encrypt certificates. |
| `ACME_EMAIL` | Empty | Optional contact address for Let's Encrypt. |
| `TLS_CERT_DIR` | `./certs` | Host directory mounted read-only at `/certs`. |
| `TLS_CERT_FILE` | Empty | Certificate file inside the container for custom TLS. Set together with `TLS_KEY_FILE`. |
| `TLS_KEY_FILE` | Empty | Private key paired with `TLS_CERT_FILE`. |
| `SMTP_HOST` | Empty | SMTP server host. Leave empty to disable email delivery. |
| `SMTP_PORT` | Empty | SMTP port. Port `465` uses implicit TLS, `587` uses STARTTLS. |
| `SMTP_USER` | Empty | SMTP username. Configure with `SMTP_PASSWORD`. |
| `SMTP_PASSWORD` | Empty | SMTP password. |
| `SMTP_FROM` | Empty | Sender address for account emails. |

Set `BASE_URL` to the public address. TLS is enabled by exactly one of these configurations:

- For Let's Encrypt, set `TLS_DOMAIN` to one or more comma-separated hostnames and optionally set `ACME_EMAIL`. Point DNS at the server and allow inbound TCP ports 80 and 443. The service handles HTTP-01 on port 80 and TLS-ALPN-01 on port 443. Its ACME cache is stored in `DATABASE_PATH`'s directory under `autocert`. SQLite backups contain only the database file, so this cache is intentionally excluded. It can be recreated by ACME after a restore.
- For an internal CA or another certificate source, mount the certificate directory read-only and set `TLS_CERT_FILE` and `TLS_KEY_FILE` to paths inside the container, for example `/certs/server.crt` and `/certs/server.key`. Both files must be readable by the non-root container user. The service reloads them after `SIGHUP` or when their modification time changes.
- For HTTP behind a proxy, leave all TLS variables empty and set `BASE_URL` to the public HTTPS address. The proxy terminates TLS and forwards HTTP to port 8080. That proxy can read and change all traffic, including passwords during sign-in, so it can also learn anonymity keys derived from those passwords. See [ADR 0002](adr/0002-anonymity-threat-model.md) and the [Privacy page](/privacy). For the stated anonymity model, the team should operate the TLS endpoint itself.

If a proxy must forward encrypted traffic without terminating TLS, use TCP passthrough. For nginx, the `stream` module can inspect SNI and pass the TLS connection through unchanged:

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

Forward plain HTTP port 80 to the service's HTTP listener so it can answer ACME HTTP-01 challenges and redirect other requests:

```nginx
server {
    listen 80;
    server_name retro.example.com;
    location / {
        proxy_pass http://127.0.0.1:8080;
    }
}
```

With HAProxy, use TCP mode and forward the TLS connection without configuring a certificate on HAProxy:

```haproxy
frontend kudoretro_tls
    bind :443
    mode tcp
    default_backend kudoretro_tls

backend kudoretro_tls
    mode tcp
    server app 127.0.0.1:8443
```

In passthrough mode KudoRetro still handles TLS, HSTS, and secure cookies. The proxy can see connection metadata such as the source address and SNI, but it does not receive the decrypted HTTP requests.

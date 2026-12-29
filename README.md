# ProxyAPI

A slim, personal fork of [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI): log in to AI providers with OAuth (Codex, Claude, Antigravity, Kimi, xAI, Copilot, Devin, Meta, Google AI Ultra, …) and use those accounts through one OpenAI / Claude / Gemini compatible API, with round-robin and failover across accounts. Everything else (plugins, routing UI, extra storage backends, TUI, LAN discovery) has been removed.

## Run locally

```bash
cp config.example.yaml config.yaml   # set access.api-keys and management.secret-key
go build -o proxyapi ./cmd/server
./proxyapi --config config.yaml
```

Open the panel at `http://127.0.0.1:8317/management.html` and log in with `management.secret-key`.

## Run on a VPS with Docker Compose

The image `ghcr.io/raflymhd101/proxyapi` (linux/amd64 and linux/arm64) is built by GitHub Actions on every push to `main` and on `v*` tags.

```bash
mkdir proxyapi && cd proxyapi
curl -fsSLO https://raw.githubusercontent.com/raflymhd101/ProxyAPI/main/docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/raflymhd101/ProxyAPI/main/config.example.yaml -o config.yaml
mkdir -p auths logs
# edit config.yaml (see below), then:
docker compose pull && docker compose up -d
```

In `config.yaml` for Docker:

- `server.host: ""` (listen on all interfaces inside the container).
- `management.allow-remote: true` — requests reach the container through Docker's network, never from localhost.
- Set strong values for `management.secret-key` and `access.api-keys`; port 8317 is public.

Port 8317 speaks plain HTTP, so keys sent to it over the internet can be read on the way. Put HTTPS in front of it:

- **Reverse proxy with TLS (recommended):** run Caddy or nginx on the VPS for your domain, proxy to `127.0.0.1:8317`, and set `PROXYAPI_PORT=127.0.0.1:8317` so the plain port is only reachable locally.
- **No domain:** set `PROXYAPI_PORT=127.0.0.1:8317` and reach it through an SSH tunnel: `ssh -L 8317:127.0.0.1:8317 user@vps`, then use `http://127.0.0.1:8317` on your machine.

Keep `management.allow-remote: true` in both cases: Docker forwards the connection, so it never arrives from localhost inside the container.

Update later with `docker compose pull && docker compose up -d`. Pin a build with `PROXYAPI_TAG=sha-<commit>` or a version tag.

If the repository is private, the image is private too: run `docker login ghcr.io` on the VPS with a GitHub token that has the `read:packages` scope.

### OAuth login on a VPS

Only port 8317 is published. After you sign in, the provider redirects your browser to `http://localhost:<port>/…` on your own machine, which fails to load — that is expected. Copy that full URL from the address bar and paste it into the callback field on the panel's OAuth Login page.

## Credits

- Based on [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) by Luis Pater, MIT License (see `LICENSE`).
- Logo: Gopher by Renée French, CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/); background removed and resized.

# Heimdall

**Distributed Node Orchestration & Health Monitoring Platform**

Instead of managing runtime state, Heimdall derives it: infrastructure becomes a
reproducible system graph evaluated across nodes via [Nix](https://nixos.org/)
flakes. Operations become messaging (ChatOps as the control plane), failures are
modeled and handled automatically, and recovery is built in. It unifies
provisioning, deployment, monitoring, and rollback with health-aware execution,
structured logging, and a REST API for live node state.

> This is the Go rewrite of Heimdall (formerly Python/FastAPI), built on **Gin**,
> **sqlc** + **SQLite**, and **discordgo**, with **Nix as a first-class citizen**
> and **no containers** anywhere — components ship as static Go binaries run
> directly under systemd (or the provided NixOS module).

---

## Features

- **Agent + control plane** — agents run workloads (`nix run <flake>`) and stream state to the control plane
- **Signed webhooks** — agent → control plane updates are HMAC-signed (timestamped, anti-replay)
- **Health + status tracking** — services are marked healthy/dead/failed from agent signals and a node heartbeat monitor
- **Log streaming** — the agent batches service logs to the control plane
- **ChatOps** — a Discord bot drives deploy/teardown/rollback/command and posts live status + down-alerts
- **Reproducible everything** — one Nix flake builds the binaries, the dev shell, and a NixOS module

---

## Architecture

```
┌──────────────────────┐        signed webhooks        ┌──────────────────────────┐
│   Agent (node host)  │ ────────────────────────────▶ │     Control Plane        │
│  - nix run services  │                                │   Gin + sqlc/SQLite      │
│  - health checks     │                                │   /webhook + /services   │
│  - log batching      │ ◀────────────────────────────  │   API + status tracking  │
└──────────────────────┘     signed /command /inspect   └──────────────────────────┘
                                                                     ▲
                                                          X-API-Key  │  REST
                                                                     │
                                                          ┌──────────────────────┐
                                                          │   Discord bot        │
                                                          │   (slash commands)   │
                                                          └──────────────────────┘
```

Agents send `node_status`, `status`, and `logs_batch` events to the control
plane's `/webhook` endpoint. All webhook payloads — and all control → agent
`/command` / `/inspect` calls — are HMAC-signed with `INFRA_API_KEY`.

## Code map

```
cmd/
  heimdall-control/   control plane entrypoint
  heimdall-agent/     node agent entrypoint
  heimdall-bot/       Discord bot entrypoint
internal/
  control/            Gin API, webhook ingest, node monitor, op dispatch
  agent/              nix run/inspect, per-service locks, health/heartbeat/log loops, state.json
  bot/                discordgo slash commands, alert loop, live monitors
  store/              domain repository over the sqlc-generated queries
  db/                 schema.sql, queries.sql, and sqlc-generated code
  agentclient/        control → agent signed HTTP client
  hmacsig/            HMAC signing/verification (agent + legacy schemes)
  config/, logging/   env helpers + structured JSON logging
nix/
  package.nix         buildGoModule package (all three binaries)
  module.nix          NixOS module (services.heimdall.{control,agent,bot})
examples/             sample service flakes the agent runs (expose `heimdall-manifest`)
```

---

## Tech stack

| Layer          | Technology              |
|----------------|-------------------------|
| Language       | Go                      |
| Web framework  | Gin                     |
| Database       | SQLite via sqlc         |
| SQLite driver  | modernc.org/sqlite (pure Go, no cgo) |
| Discord        | bwmarrin/discordgo      |
| Build / dev env| Nix flake + direnv      |
| Process mgmt   | systemd (no containers) |

---

## Getting started

### Prerequisites

- [Nix](https://nixos.org/) with flakes enabled. That's it — the dev shell pins Go, sqlc, and SQLite.

```bash
nix develop          # enter the dev shell (Go + sqlc + sqlite + tools)
# or, with direnv:
direnv allow
```

### Run it locally

```bash
cp .env.example .env       # set at least INFRA_API_KEY and INFRA_API_URL
chmod +x ./start.sh
./start.sh                 # builds with Nix, starts control + agent (+ bot if DISCORD_TOKEN set)
```

Or run components individually:

```bash
nix run .#control          # control plane  (also: nix run .)
nix run .#agent            # node agent
nix run .#bot              # Discord bot
```

Build the binaries:

```bash
nix build .#heimdall       # -> ./result/bin/{heimdall-control,heimdall-agent,heimdall-bot}
```

### Configuration

All configuration is via environment variables (see `.env.example`). The key one
is `INFRA_API_KEY`, the shared secret for the `X-API-Key` header and HMAC webhook
signing.

---

## Service flakes (the manifest contract)

A deployable service is any flake that exposes a `heimdall-manifest` attribute:

```nix
heimdall-manifest = {
  commands = {
    deploy = "default";          # an app/package attr; resolves to <flake>#default for `nix run`
  };
  healthcheck_url = "http://127.0.0.1:5000/";
};
```

The agent evaluates this with `nix eval <flake>#heimdall-manifest --json` during
`/inspect`, and runs the resolved command with `nix run` on deploy. See
`examples/` for working API/worker/node services.

---

## Deploying on NixOS

The flake ships a NixOS module — no containers, fully declarative:

```nix
{
  inputs.heimdall.url = "github:Blazzzeee/heimdall_py";

  # in your configuration.nix:
  imports = [ heimdall.nixosModules.default ];
  nixpkgs.overlays = [ heimdall.overlays.default ];

  services.heimdall = {
    environmentFile = "/etc/heimdall.env";   # INFRA_API_KEY=... (+ DISCORD_TOKEN for the bot)
    control.enable = true;
    agent = { enable = true; controlUrl = "http://localhost:8000"; };
    bot.enable = true;
  };
}
```

For non-NixOS hosts, see `systemd/README.md` for user-service units.

---

## Database & sqlc

The schema lives in `internal/db/schema.sql` and queries in
`internal/db/queries.sql`. After changing either, regenerate the typed Go code:

```bash
sqlc generate
```

The control plane creates the schema on startup (idempotent), so there is no
separate migration step for a fresh database.

---

## Running tests

```bash
go test ./...            # unit + cross-component integration tests
go test -race ./...      # with the race detector
```

The suite covers the API handlers, webhook HMAC verification, the node monitor,
the agent's command lifecycle and HMAC middleware, and a full control↔agent
round-trip across two live servers.

---

## Contributing

1. Fork the repo and create a branch from `master`
2. Follow the `ft.<feature>` naming convention for feature branches
3. Add or update tests for any changed behaviour (`go test ./...`)
4. Run `gofmt`/`go vet` and open a pull request with a clear description

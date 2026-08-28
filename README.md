# DevMap

**htop for application architecture.**

DevMap discovers what is running on your machine — processes, ports, containers, projects — correlates it into services, and explains how those services fit together.

```
$ devmap

DEVMAP  local runtime topology

APPLICATIONS

shop
  ├─ web              frontend · next.js     :3000    node         host
  │  └─→ shop-api :8080 http                 82%
  ├─ shop-api         backend · express      :8080    node         host
     ├─→ postgres :5432 postgresql           99%
     └─→ redis :6379 redis                   99%

INFRASTRUCTURE

  SERVICE   TYPE                   PORT   PROCESS   SOURCE  DETAIL
  postgres  database · postgresql  :5432  postgres  docker  postgres:16      shop-postgres
  redis     cache · redis          :6379  redis     docker  redis:7-alpine   shop-redis

4 services, 3 dependencies, 2 containers
```

`lsof` tells you a port is taken. `docker ps` tells you a container exists. `ps` tells you a process is running. DevMap joins all three to the project on disk and tells you what you are actually looking at.

---

## Install

```sh
go install github.com/karthickprabakaran/devmap/cmd/devmap@latest
```

Or build from source:

```sh
git clone https://github.com/karthickprabakaran/devmap
cd devmap
make build      # -> bin/devmap
```

DevMap is a single binary with no runtime dependencies, no daemon, no database, and no network calls.

---

## Commands

| Command | Answers |
| --- | --- |
| `devmap` | What is running? |
| `devmap ports` | Which process owns each port? |
| `devmap ps` | Which processes are serving something? |
| `devmap inspect <port\|pid\|name>` | What exactly is this thing? |
| `devmap why <port>` | Why is this port occupied, and how do I free it? |
| `devmap graph` | How does my local stack fit together? |
| `devmap watch` | What is changing right now? |
| `devmap doctor` | What looks broken? |

Every command accepts `--json`.

### `devmap why` — the one you will actually use

```
$ devmap why 8080

Port 8080 is occupied.

PROCESS
  node
  PID           18292
  User          dev
  Started       21:58:40
  Command       node server.js
  Directory     ~/projects/shop/api

APPLICATION
  shop
  Project       shop-api

WHAT IT IS
  backend (express)  96%

  observed   pid 18292 is node (process, 99%)
  observed   listening on 127.0.0.1:8080/tcp (socket, 99%)
  observed   working directory belongs to shop-api (package.json) (project, 90%)
  configured package.json declares express (manifest, 85%)
  inferred   connects to local cache and database (connections, 60%)
  guessed    port 8080 is conventionally backend (port, 35%)

IT TALKS TO
  → postgres :5432                99%
  → redis :6379                   99%

STOPPING IT AFFECTS
  web

TO FREE THE PORT
  kill 18292
```

### `devmap inspect`

Resolves its argument the way you mean it: a number something is listening on is a port, a number matching a running process is a pid, anything else is a service name. Add `-v` to see evidence and the configuration variables that describe the topology (credentials redacted).

### `devmap graph`

```
$ devmap graph --format mermaid
flowchart LR
    subgraph app_shop["shop"]
        svc_host_18450["web<br/>:3000<br/>next.js"]
        svc_host_18292["shop-api<br/>:8080<br/>express"]
    end
    svc_docker_shop_postgres["postgres<br/>:5432<br/>postgresql"]
    svc_host_18450 -.->|http 82%| svc_host_18292
    svc_host_18292 -->|postgresql 99%| svc_docker_shop_postgres
```

Formats: `terminal` (default), `mermaid`, `dot`, `json`. A **dashed** edge was configured but never observed; a **solid** edge carries real traffic.

### `devmap watch`

```
$ devmap watch

Watching local topology (every 2s, ctrl-c to stop)

21:31:04 + postgres  database on :5432 (docker)
21:31:05 + shop-api → postgres
21:31:07 + web  frontend on :3000
21:31:08 + web → shop-api
21:31:09 - shop-api → redis
```

### `devmap doctor`

```
$ devmap doctor

2 issues detected

[1] error   shop-api expects a service on port 5432
    DATABASE_URL points at postgres://app:<redacted>@localhost:5432/app but nothing is listening there
    try: start the missing service, or correct DATABASE_URL

[2] warning Port 3000 is claimed by 2 services
    web, storybook
    try: devmap why 3000
```

---

## Facts before guesses

Every classification and every relationship carries the evidence that produced it, ranked by how much it proves:

| Evidence | Means |
| --- | --- |
| `observed` | Read from the OS, the container runtime, or an open socket |
| `configured` | Stated by you — an environment variable, a manifest, a compose file |
| `inferred` | Derived by combining other evidence |
| `guessed` | A heuristic with nothing behind it, such as a port number |

Independent evidence combines with a noisy-OR, so agreeing signals reinforce each other — and nothing ever reaches 100%, because DevMap is always inferring.

This is why a port number alone will not classify a service. Something holding `:5000` is reported as `unknown`, with the rejected evidence still visible, rather than being called a backend on a convention.

---

## What DevMap will not do

- **Never guess silently.** Weak relationships are shown with their confidence, not hidden or promoted.
- **Never print your secrets.** Environment variables are read for topology and redacted before display; `DATABASE_URL` keeps its host, port and database and loses its password. Environments are never written to JSON.
- **Never require root.** It runs as you, reports what it could not see, and tells you when `sudo` would show more.
- **Never phone home.** No telemetry, no network calls, no storage.
- **Never fail as a whole.** Providers fail independently: no Docker daemon costs you the container view and nothing else.

Container network membership is recorded but never treated as a dependency. Two containers on `shop_default` *can* talk to each other; that is not evidence that they *do*.

---

## Configuration

Optional, at `~/.config/devmap/config.yaml`. DevMap is useful with no config at all; the file exists to silence the noise your particular machine has.

```yaml
discovery:
  docker: true

classification:
  confidence_threshold: 0.0   # hide dependencies weaker than this

ignore:
  processes: [rapportd, sharingd]
  ports: [5000, 7000]
```

Use `--all` to see past the filters for one run.

---

## JSON

```sh
devmap --json | jq '.services[] | select(.type == "backend")'
devmap why 8080 --json | jq '.services[0].process.pid'
devmap doctor --json | jq '.findings[] | select(.severity == "error")'
```

The document is versioned (`"version": "1"`) and the schema is a promise — it changes only with the version.

---

## How it works

```
DISCOVER → NORMALIZE → CORRELATE → CLASSIFY → BUILD GRAPH → ANALYZE → RENDER
```

The central achievement is the correlation chain:

```
port → socket → pid → process → project → service → container → dependency
```

Discovery providers run concurrently and know about operating systems. Nothing above them does — correlation, classification and rendering only ever see normalized models.

```
internal/
  discovery/     process, network and container providers, one per platform
  model/         normalized types: process, endpoint, connection, container, service, evidence, graph
  project/       manifest and repository detection
  correlate/     joins sockets, pids, containers and projects into services and dependencies
  classify/      rule-based service classification with combined evidence
  topology/      graph builder, snapshot diffing, diagnostics
  render/        terminal, JSON, Mermaid and DOT renderers
  redact/        credential removal
```

See [docs/architecture.md](docs/architecture.md) for the detail.

### Platform support

| | Processes | Ports & connections | Environments |
| --- | --- | --- | --- |
| **Linux** | `/proc` (native) | `/proc/net` + fd walk (native) | `/proc/[pid]/environ` |
| **macOS** | `ps` | `lsof` merged with `netstat` | `ps -E`, where the OS permits |
| **Windows** | — | — | — |

Containers work identically everywhere: DevMap speaks the Docker Engine API over its socket, so Docker Desktop, Colima, OrbStack, Rancher Desktop and Podman all work without configuration.

On macOS, `lsof` sees only your own sockets without `sudo`, so DevMap merges in `netstat` — a port owned by another user stays visible and is honestly labelled as unattributed, rather than vanishing.

---

## Development

```sh
make test     # go test ./...
make lint     # golangci-lint run
make cross    # build every supported platform
make check    # fmt, vet, test
```

The suite drives the real providers over recorded output from a mixed stack (`testdata/`), so the parse → correlate → classify → graph path is exercised for every platform on any platform. `internal/topology/pipeline_test.go` is the test the product rests on.

---

## Roadmap

Shipped: process, port and container discovery; pid, container and project correlation; dependency detection from sockets and configuration; classification with evidence; `inspect`, `why`, `ports`, `ps`, `graph`, `watch`, `doctor`; terminal, JSON, Mermaid and DOT output.

Next:

- `devmap tui` — an interactive Bubble Tea view
- Native macOS discovery through `proc_pidinfo`, replacing the `lsof` fallback
- Windows providers
- Protocol detection on the wire, so an edge is labelled from what it speaks rather than from the port
- Podman, Kubernetes, systemd and PM2 providers behind the existing interfaces

---

## License

MIT

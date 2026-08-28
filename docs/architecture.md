# Architecture

DevMap is a pipeline. Each stage knows only about the stage below it, and the
boundary between "what the machine says" and "what we conclude" is enforced by
the package layout rather than by convention.

```
                    +---------------------------+
                    |        CLI (cobra)        |
                    +-------------+-------------+
                                  |
                    +-------------v-------------+
                    |      topology.Pipeline    |
                    +-------------+-------------+
                                  |
        +-------------------------+-------------------------+
        |                         |                         |
+-------v-------+        +--------v-------+        +--------v-------+
| process       |        | network        |        | docker         |
| provider      |        | provider       |        | provider       |
+-------+-------+        +--------+-------+        +--------+-------+
        |                         |                         |
    OS APIs                sockets / lsof            Engine API socket
        |                         |                         |
        +-------------------------+-------------------------+
                                  |
                    +-------------v-------------+
                    |     normalized model      |   model.Process
                    +-------------+-------------+   model.Listener
                                  |                 model.Connection
                    +-------------v-------------+   model.Container
                    |    correlation engine     |
                    +-------------+-------------+
                                  |
                    +-------------v-------------+
                    |        classifier         |
                    +-------------+-------------+
                                  |
                    +-------------v-------------+
                    |       runtime graph       |
                    +-------------+-------------+
                                  |
        +-------------------------+-------------------------+
        |                         |                         |
+-------v-------+        +--------v-------+        +--------v-------+
| terminal      |        | JSON           |        | mermaid / dot  |
+---------------+        +----------------+        +----------------+
```

## Discovery

Three provider interfaces, one implementation per platform:

```go
type ProcessProvider interface {
    Name() string
    Degraded() string
    ListProcesses(ctx context.Context) ([]model.Process, error)
    GetProcess(ctx context.Context, pid int) (*model.Process, error)
}

type NetworkProvider interface {
    Name() string
    Degraded() string
    ListListeners(ctx context.Context) ([]model.Listener, error)
    ListConnections(ctx context.Context) ([]model.Connection, error)
}

type ContainerProvider interface {
    Name() string
    ListContainers(ctx context.Context, opts Options) ([]model.Container, error)
    InspectContainer(ctx context.Context, id string) (*model.Container, error)
}
```

`Degraded()` is what keeps the tool honest. A provider that could see the
sockets but not their owners says so, and the note reaches the user instead of
being swallowed into an incomplete map that looks complete.

Providers run concurrently under one deadline and fail independently. The
coordinator records a `ProviderStatus` for each — available, count, reason,
degradation — and every renderer surfaces them.

### Linux

`/proc` is read directly, with no shelling out. Sockets come from
`/proc/net/{tcp,tcp6,udp,udp6}`, which identifies each socket by inode and
names no process; the owner is recovered by walking every `/proc/[pid]/fd` and
reading the `socket:[inode]` symlinks. Directories belonging to other users are
unreadable, which is exactly why some sockets end up unattributed.

### macOS

`ps` and `lsof` behind the same interfaces, with all parsing in pure functions
over an `io.Reader` so a native `proc_pidinfo` implementation can replace the
subprocess without touching anything above the provider boundary.

Two socket sources are merged because neither suffices: `lsof` attributes
sockets to processes but, unprivileged, shows only your own; `netstat` shows
every socket and names no owner. The union keeps another user's port visible
and labelled as unattributed.

### Containers

DevMap speaks HTTP to the daemon socket rather than parsing `docker ps`. The
CLI's output is a presentation format that changes between releases; the Engine
API is versioned and returns the container's host PID, which is the link
between a container and a real process. Speaking the API directly also means
Podman works unchanged, and it costs no dependency: `net/http` over a unix
socket is the whole client.

## Correlation

The centre of the product. Each provider sees one facet and none sees a
service.

```
:5432 → socket → pid 901 (docker-proxy) → published by shop-postgres
                                        → image postgres:16
                                        → host pid 28391

:8080 → socket → pid 18292 → node server.js
                           → cwd ~/projects/shop/api
                           → package.json → express
                           → DATABASE_URL → :5432
```

Two rules do most of the work:

- **A published container port belongs to its container.** The host socket is
  held by a forwarding helper (`docker-proxy`, `com.docker.backend`, vpnkit).
  Reporting that helper as the service would be true and useless.
- **A process is one service, however many sockets it holds.** A server bound
  to `127.0.0.1` and `::1` is one thing.

### Dependencies

Two independent sources, kept distinct all the way to the output:

| Source | Evidence | Confidence |
| --- | --- | --- |
| An open socket to a local port another service owns | `observed` | 0.95, plus 0.6 for a connection pool |
| A `*_URL` / `*_HOST` variable naming a local port or a container on a shared network | `configured` | 0.82 loopback, 0.70 by container name |

An observed connection proves traffic flows. A `DATABASE_URL` proves only
intent. Conflating them would be the easiest way to make the tool
untrustworthy, so the renderers keep them apart too — a configured-only edge is
drawn dashed.

Configuration naming a local address that nothing serves is not a dependency;
it is a broken one, recorded as `MissingDependency` and reported by
`devmap doctor`.

## Classification

Six rules, each contributing zero or more signals with their own evidence:

| Rule | Evidence | Typical confidence |
| --- | --- | --- |
| `ImageRule` | observed | 0.97 for an official image |
| `ExecutableRule` | observed | 0.95 for a known binary |
| `ManifestRule` | configured | 0.5 – 0.9 by how conclusive the package is |
| `CommandRule` | observed | 0.5 – 0.9 by how specific the invocation is |
| `ConnectionRule` | inferred | 0.6 |
| `PortRule` | guessed | 0.35 application, 0.55 infrastructure |

Evidence is grouped by the type it argues for and combined per type, so
competing rules compete rather than the last one winning. The best type must
clear `classify.MinConfidence` (0.5) — deliberately above what any single
guessed signal can contribute — or the answer is `unknown` with the rejected
evidence still attached.

## Confidence

Independent evidence combines with a noisy-OR:

```
confidence = 1 - Π(1 - cᵢ)
```

One 0.6 stays 0.6; two 0.6s become 0.84. It is monotonic in every input, and
capped below 1: nothing here is ever certain, and the display caps at 99% to
match.

## The graph

Everything ends up in one in-memory graph — a map and a slice, which is the
right amount of machinery for a developer machine.

**Nodes:** service, process, container, port, network, application, project.
**Edges:** `listens_on`, `contains`, `exposes`, `connects_to`, `depends_on`,
`communicates_with`, `belongs_to`.

Adding the same edge twice merges its evidence and recombines the confidence,
which is how independent providers reinforce one relationship instead of
producing two.

Every renderer reads this graph. The terminal view, the JSON contract and the
Mermaid export cannot disagree about the architecture, because there is only
one architecture to read.

## Testing

The providers are driven over recorded output from a mixed stack in
`testdata/`, so the whole parse → correlate → classify → graph path runs for
every platform on any platform. `internal/topology/pipeline_test.go` asserts
the shape that comes out: containers own their published ports, the forwarder
is not a service, the exited container is not running, observed and configured
evidence both reach the dependency, and no credential survives into evidence.

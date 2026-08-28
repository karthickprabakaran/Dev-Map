package correlate

import (
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/redact"
)

// Dependencies resolves relationships between services from two independent
// sources: sockets that are actually open, and configuration that says where a
// service expects to find its peers.
//
// The two are kept distinct all the way to the output. An observed connection
// proves traffic is flowing; a DATABASE_URL only proves intent. Both are
// useful, and conflating them would be the single easiest way to make the tool
// untrustworthy.
func (c *Correlator) Dependencies(snap *model.Snapshot) {
	if len(snap.Services) == 0 {
		return
	}
	ports := portOwners(snap)
	hosts := hostAliases(snap)
	locals := localAddresses()

	for i := range snap.Services {
		svc := &snap.Services[i]
		deps := map[string]*model.Dependency{}

		addObservedDependencies(svc, ports, locals, deps)
		svc.Missing = addConfiguredDependencies(svc, ports, hosts, deps)

		svc.Dependencies = finalizeDependencies(deps, snap)
	}
}

// portOwners maps every listening port to the service that owns it.
func portOwners(snap *model.Snapshot) map[int]string {
	owners := map[int]string{}
	for i := range snap.Services {
		for _, e := range snap.Services[i].Endpoints {
			if e.Port == 0 {
				continue
			}
			if _, taken := owners[e.Port]; !taken {
				owners[e.Port] = snap.Services[i].ID
			}
		}
	}
	return owners
}

// hostAliases maps the names a service can be reached by inside a container
// network — its container name and its compose service name — to its id. This
// is what resolves "postgres://db:5432" in a compose stack.
func hostAliases(snap *model.Snapshot) map[string]string {
	aliases := map[string]string{}
	for i := range snap.Services {
		svc := &snap.Services[i]
		if svc.Container == nil {
			continue
		}
		if name := svc.Container.Name; name != "" {
			aliases[strings.ToLower(name)] = svc.ID
		}
		if name := svc.Container.ComposeService(); name != "" {
			aliases[strings.ToLower(name)] = svc.ID
		}
	}
	return aliases
}

// addObservedDependencies turns open sockets into edges. Only connections to
// this machine count: a request to an external API is not part of the local
// topology.
func addObservedDependencies(svc *model.Service, ports map[int]string, locals map[string]bool, deps map[string]*model.Dependency) {
	type observation struct {
		count int
		port  int
	}
	seen := map[string]*observation{}
	for _, conn := range svc.Connections {
		if !isLocalAddress(conn.Remote.Address, locals) {
			continue
		}
		target, ok := ports[conn.Remote.Port]
		if !ok || target == svc.ID {
			continue
		}
		obs, known := seen[target]
		if !known {
			obs = &observation{port: conn.Remote.Port}
			seen[target] = obs
			dep := ensureDep(deps, target)
			dep.Evidence = append(dep.Evidence, model.Observed("connection",
				fmt.Sprintf("tcp connection to %s", conn.Remote), 0.95))
			dep.Protocol = protocolForPort(conn.Remote.Port)
		}
		obs.count++
	}
	// A connection pool is stronger evidence than a single socket: one
	// connection could be a stray health check, twenty is a dependency.
	for target, obs := range seen {
		if obs.count > 1 {
			deps[target].Evidence = append(deps[target].Evidence, model.Observed("connection",
				fmt.Sprintf("%d open connections to port %d", obs.count, obs.port), 0.6))
		}
	}
}

// addConfiguredDependencies reads the service's environment for addresses that
// point at other local services.
func addConfiguredDependencies(svc *model.Service, ports map[int]string, hosts map[string]string, deps map[string]*model.Dependency) []model.MissingDependency {
	env := serviceEnv(svc)
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var missing []model.MissingDependency
	for _, key := range keys {
		if !looksLikeAddressKey(key) {
			continue
		}
		ref, ok := parseAddressValue(env[key])
		if !ok {
			continue
		}
		target := resolveTarget(ref, ports, hosts)
		if target == "" {
			// The configuration names a local address that nothing is
			// serving. That is not a dependency, it is a broken one, and it
			// is recorded so that `devmap doctor` can report it.
			if isLocalHostname(ref.host) {
				missing = append(missing, model.MissingDependency{
					Key:     key,
					Address: redact.Value(key, env[key]),
					Host:    ref.host,
					Port:    ref.port,
				})
			}
			continue
		}
		if target == svc.ID {
			continue
		}
		dep := ensureDep(deps, target)
		dep.Evidence = append(dep.Evidence, model.Configured("env",
			fmt.Sprintf("%s=%s", key, redact.Value(key, env[key])), configuredConfidence(ref)))
		if dep.Protocol == "" {
			dep.Protocol = ref.scheme
			if dep.Protocol == "" {
				dep.Protocol = protocolForPort(ref.port)
			}
		}
	}
	return missing
}

// serviceEnv returns the environment to search, preferring the container's
// declared environment over the host process's.
func serviceEnv(svc *model.Service) map[string]string {
	if svc.Container != nil && len(svc.Container.Env) > 0 {
		return svc.Container.Env
	}
	if svc.Process != nil {
		return svc.Process.Env
	}
	return nil
}

// addressKeySuffixes are the variable-name endings that conventionally hold an
// address. Matching on the name first keeps the search cheap and avoids
// treating arbitrary values as topology.
var addressKeySuffixes = []string{"_URL", "_URI", "_HOST", "_ADDR", "_ADDRESS", "_ENDPOINT", "_DSN", "_SERVER", "_BROKER", "_BROKERS", "_CONNECTION", "_CONNECTION_STRING"}

func looksLikeAddressKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, suffix := range addressKeySuffixes {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	switch upper {
	case "DATABASE_URL", "REDIS_URL", "MONGO_URL", "AMQP_URL", "DSN", "PGHOST", "MYSQL_HOST":
		return true
	}
	return false
}

// addressRef is a parsed address found in configuration.
type addressRef struct {
	scheme string
	host   string
	port   int
}

// parseAddressValue extracts a host and port from a configuration value,
// handling connection strings, bare host:port pairs and comma-separated broker
// lists.
func parseAddressValue(value string) (addressRef, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return addressRef{}, false
	}
	// Broker lists name several peers; the first is representative.
	if i := strings.IndexAny(value, ","); i > 0 {
		value = value[:i]
	}
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || u.Host == "" {
			return addressRef{}, false
		}
		port := 0
		if p := u.Port(); p != "" {
			port, _ = strconv.Atoi(p)
		} else {
			port = defaultPortForScheme(u.Scheme)
		}
		if port == 0 {
			return addressRef{}, false
		}
		return addressRef{scheme: u.Scheme, host: strings.ToLower(u.Hostname()), port: port}, true
	}
	host, portStr, err := net.SplitHostPort(value)
	if err != nil {
		return addressRef{}, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port == 0 {
		return addressRef{}, false
	}
	return addressRef{host: strings.ToLower(host), port: port}, true
}

// resolveTarget maps a configured address onto a discovered service.
func resolveTarget(ref addressRef, ports map[int]string, hosts map[string]string) string {
	if isLocalHostname(ref.host) {
		return ports[ref.port]
	}
	// A non-local hostname may still be a container reachable by name on a
	// shared container network.
	if id, ok := hosts[ref.host]; ok {
		return id
	}
	return ""
}

// configuredConfidence rates how much a configuration entry proves.
//
// An address pointing at loopback is near-certain to mean the local service on
// that port; a container name resolved through a shared network is strong but
// not equally certain, because nothing observed says the connection was ever
// made.
func configuredConfidence(ref addressRef) float64 {
	if isLocalHostname(ref.host) {
		return 0.82
	}
	return 0.7
}

func isLocalHostname(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0", "host.docker.internal", "docker.for.mac.localhost", "host.containers.internal", "":
		return true
	}
	return false
}

// localAddresses returns every address that refers to this machine, so that a
// connection to a LAN interface address is recognized as local.
func localAddresses() map[string]bool {
	locals := map[string]bool{"127.0.0.1": true, "::1": true}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return locals
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok {
			locals[ipnet.IP.String()] = true
		}
	}
	return locals
}

func isLocalAddress(address string, locals map[string]bool) bool {
	if locals[address] {
		return true
	}
	ip := net.ParseIP(address)
	return ip != nil && ip.IsLoopback()
}

// wellKnownProtocols names the wire protocol conventionally served on a port,
// used only to label an edge that was established by other evidence.
var wellKnownProtocols = map[int]string{
	80:    "http",
	443:   "https",
	3306:  "mysql",
	5432:  "postgresql",
	6379:  "redis",
	27017: "mongodb",
	5672:  "amqp",
	9092:  "kafka",
	9200:  "elasticsearch",
	11211: "memcached",
	1025:  "smtp",
	25:    "smtp",
	9000:  "s3",
	2379:  "etcd",
	8500:  "consul",
	53:    "dns",
}

func protocolForPort(port int) string { return wellKnownProtocols[port] }

func defaultPortForScheme(scheme string) int {
	switch strings.ToLower(scheme) {
	case "http":
		return 80
	case "https":
		return 443
	case "postgres", "postgresql":
		return 5432
	case "mysql":
		return 3306
	case "redis", "rediss":
		return 6379
	case "mongodb":
		return 27017
	case "amqp":
		return 5672
	case "kafka":
		return 9092
	}
	return 0
}

func ensureDep(deps map[string]*model.Dependency, target string) *model.Dependency {
	if dep, ok := deps[target]; ok {
		return dep
	}
	dep := &model.Dependency{Target: target}
	deps[target] = dep
	return dep
}

// finalizeDependencies scores each dependency from its accumulated evidence
// and names its target.
func finalizeDependencies(deps map[string]*model.Dependency, snap *model.Snapshot) []model.Dependency {
	if len(deps) == 0 {
		return nil
	}
	out := make([]model.Dependency, 0, len(deps))
	for _, dep := range deps {
		dep.Confidence = model.CombineConfidence(dep.Evidence)
		model.SortEvidence(dep.Evidence)
		if target := snap.Service(dep.Target); target != nil {
			dep.TargetName = target.Name
		}
		out = append(out, *dep)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].Target < out[j].Target
	})
	return out
}

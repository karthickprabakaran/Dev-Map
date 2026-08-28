package classify

import (
	"fmt"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// knownImage describes what a container image runs.
type knownImage struct {
	Type      model.ServiceType
	Name      string
	Framework string
}

// imageCatalog maps image names to what they are. An official image is one of
// the strongest signals available: postgres:16 is a PostgreSQL server, and no
// amount of contrary heuristics should outvote that.
var imageCatalog = map[string]knownImage{
	"postgres":                     {model.ServiceDatabase, "postgres", "postgresql"},
	"postgis/postgis":              {model.ServiceDatabase, "postgis", "postgresql"},
	"pgvector/pgvector":            {model.ServiceDatabase, "pgvector", "postgresql"},
	"mysql":                        {model.ServiceDatabase, "mysql", "mysql"},
	"mariadb":                      {model.ServiceDatabase, "mariadb", "mariadb"},
	"mongo":                        {model.ServiceDatabase, "mongo", "mongodb"},
	"cockroachdb/cockroach":        {model.ServiceDatabase, "cockroach", "cockroachdb"},
	"clickhouse/clickhouse-server": {model.ServiceDatabase, "clickhouse", "clickhouse"},
	"redis":                        {model.ServiceCache, "redis", "redis"},
	"valkey/valkey":                {model.ServiceCache, "valkey", "valkey"},
	"memcached":                    {model.ServiceCache, "memcached", "memcached"},
	"rabbitmq":                     {model.ServiceQueue, "rabbitmq", "amqp"},
	"nats":                         {model.ServiceQueue, "nats", "nats"},
	"confluentinc/cp-kafka":        {model.ServiceQueue, "kafka", "kafka"},
	"apache/kafka":                 {model.ServiceQueue, "kafka", "kafka"},
	"bitnami/kafka":                {model.ServiceQueue, "kafka", "kafka"},
	"nginx":                        {model.ServiceProxy, "nginx", "nginx"},
	"traefik":                      {model.ServiceProxy, "traefik", "traefik"},
	"haproxy":                      {model.ServiceProxy, "haproxy", "haproxy"},
	"caddy":                        {model.ServiceProxy, "caddy", "caddy"},
	"envoyproxy/envoy":             {model.ServiceProxy, "envoy", "envoy"},
	"elasticsearch":                {model.ServiceSearch, "elasticsearch", "elasticsearch"},
	"opensearchproject/opensearch": {model.ServiceSearch, "opensearch", "opensearch"},
	"getmeili/meilisearch":         {model.ServiceSearch, "meilisearch", "meilisearch"},
	"typesense/typesense":          {model.ServiceSearch, "typesense", "typesense"},
	"minio/minio":                  {model.ServiceStorage, "minio", "s3"},
	"localstack/localstack":        {model.ServiceStorage, "localstack", "aws"},
	"prom/prometheus":              {model.ServiceMonitor, "prometheus", "prometheus"},
	"grafana/grafana":              {model.ServiceMonitor, "grafana", "grafana"},
	"jaegertracing/all-in-one":     {model.ServiceMonitor, "jaeger", "jaeger"},
	"mailhog/mailhog":              {model.ServiceMail, "mailhog", "smtp"},
	"axllent/mailpit":              {model.ServiceMail, "mailpit", "smtp"},
}

// imageKeywords catch images that are not in the catalog but name themselves
// clearly, such as a company's own "acme/postgres-primary".
var imageKeywords = []struct {
	keyword string
	entry   knownImage
}{
	{"postgres", knownImage{model.ServiceDatabase, "", "postgresql"}},
	{"mysql", knownImage{model.ServiceDatabase, "", "mysql"}},
	{"mongo", knownImage{model.ServiceDatabase, "", "mongodb"}},
	{"redis", knownImage{model.ServiceCache, "", "redis"}},
	{"kafka", knownImage{model.ServiceQueue, "", "kafka"}},
	{"rabbit", knownImage{model.ServiceQueue, "", "amqp"}},
	{"nginx", knownImage{model.ServiceProxy, "", "nginx"}},
	{"elastic", knownImage{model.ServiceSearch, "", "elasticsearch"}},
	{"minio", knownImage{model.ServiceStorage, "", "s3"}},
}

// ImageRule classifies a containerized service from its image.
type ImageRule struct{}

// Name implements Rule.
func (ImageRule) Name() string { return "image" }

// Classify implements Rule.
func (ImageRule) Classify(svc *model.Service, _ *Context) []Signal {
	if svc.Container == nil {
		return nil
	}
	image := svc.Container.ImageName()
	if entry, ok := imageCatalog[image]; ok {
		return []Signal{{
			Type:      entry.Type,
			Framework: entry.Framework,
			Evidence: model.Observed("image",
				fmt.Sprintf("official %s image (%s)", entry.Name, svc.Container.Image), 0.97),
		}}
	}
	lower := strings.ToLower(image)
	for _, kw := range imageKeywords {
		if !strings.Contains(lower, kw.keyword) {
			continue
		}
		return []Signal{{
			Type:      kw.entry.Type,
			Framework: kw.entry.Framework,
			Evidence: model.Inferred("image",
				fmt.Sprintf("image name %q contains %q", image, kw.keyword), 0.75),
		}}
	}
	return nil
}

// knownExecutable describes what a binary is when run directly on the host.
var executableCatalog = map[string]knownImage{
	"postgres":      {model.ServiceDatabase, "postgres", "postgresql"},
	"postmaster":    {model.ServiceDatabase, "postgres", "postgresql"},
	"mysqld":        {model.ServiceDatabase, "mysql", "mysql"},
	"mariadbd":      {model.ServiceDatabase, "mariadb", "mariadb"},
	"mongod":        {model.ServiceDatabase, "mongo", "mongodb"},
	"redis-server":  {model.ServiceCache, "redis", "redis"},
	"valkey-server": {model.ServiceCache, "valkey", "valkey"},
	"memcached":     {model.ServiceCache, "memcached", "memcached"},
	"nginx":         {model.ServiceProxy, "nginx", "nginx"},
	"caddy":         {model.ServiceProxy, "caddy", "caddy"},
	"haproxy":       {model.ServiceProxy, "haproxy", "haproxy"},
	"traefik":       {model.ServiceProxy, "traefik", "traefik"},
	"beam.smp":      {model.ServiceBackend, "", "erlang"},
	"elasticsearch": {model.ServiceSearch, "elasticsearch", "elasticsearch"},
	"meilisearch":   {model.ServiceSearch, "meilisearch", "meilisearch"},
	"minio":         {model.ServiceStorage, "minio", "s3"},
}

// ExecutableRule classifies a host service from the binary it runs, which
// covers everything installed through a package manager rather than Docker.
type ExecutableRule struct{}

// Name implements Rule.
func (ExecutableRule) Name() string { return "executable" }

// Classify implements Rule.
func (ExecutableRule) Classify(svc *model.Service, _ *Context) []Signal {
	if svc.Process == nil {
		return nil
	}
	name := strings.ToLower(svc.Process.Name)
	entry, ok := executableCatalog[name]
	if !ok {
		return nil
	}
	signal := Signal{
		Type:      entry.Type,
		Framework: entry.Framework,
		Evidence: model.Observed("process",
			fmt.Sprintf("process executable is %s", svc.Process.Name), 0.95),
	}
	if entry.Name != "" && svc.Container == nil {
		signal.Name = entry.Name
	}
	return []Signal{signal}
}

// frameworkDependency maps a declared dependency to what the project is.
type frameworkDependency struct {
	pkg       string
	typ       model.ServiceType
	framework string
	// confidence reflects how conclusive the dependency is on its own: next
	// only ever builds a frontend, whereas express is used for both APIs and
	// static file servers.
	confidence float64
}

var manifestCatalog = []frameworkDependency{
	// Node frontends.
	{"next", model.ServiceFrontend, "next.js", 0.9},
	{"nuxt", model.ServiceFrontend, "nuxt", 0.9},
	{"@remix-run/dev", model.ServiceFrontend, "remix", 0.9},
	{"@sveltejs/kit", model.ServiceFrontend, "sveltekit", 0.9},
	{"@angular/core", model.ServiceFrontend, "angular", 0.9},
	{"gatsby", model.ServiceFrontend, "gatsby", 0.9},
	{"astro", model.ServiceFrontend, "astro", 0.9},
	{"vite", model.ServiceFrontend, "vite", 0.75},
	{"react-scripts", model.ServiceFrontend, "create-react-app", 0.9},
	{"webpack-dev-server", model.ServiceFrontend, "webpack", 0.7},
	{"vue", model.ServiceFrontend, "vue", 0.6},
	{"react", model.ServiceFrontend, "react", 0.5},
	// Node backends.
	{"express", model.ServiceBackend, "express", 0.85},
	{"fastify", model.ServiceBackend, "fastify", 0.9},
	{"koa", model.ServiceBackend, "koa", 0.85},
	{"@nestjs/core", model.ServiceBackend, "nestjs", 0.9},
	{"hapi", model.ServiceBackend, "hapi", 0.85},
	{"@hono/node-server", model.ServiceBackend, "hono", 0.85},
	{"apollo-server", model.ServiceBackend, "apollo", 0.85},
	{"graphql-yoga", model.ServiceBackend, "graphql-yoga", 0.85},
	{"socket.io", model.ServiceBackend, "socket.io", 0.6},
	{"bullmq", model.ServiceWorker, "bullmq", 0.6},
	// Python.
	{"django", model.ServiceBackend, "django", 0.9},
	{"flask", model.ServiceBackend, "flask", 0.9},
	{"fastapi", model.ServiceBackend, "fastapi", 0.9},
	{"starlette", model.ServiceBackend, "starlette", 0.8},
	{"tornado", model.ServiceBackend, "tornado", 0.8},
	{"celery", model.ServiceWorker, "celery", 0.75},
	// Ruby, PHP, Java, Go, Rust.
	{"rails", model.ServiceBackend, "rails", 0.9},
	{"sinatra", model.ServiceBackend, "sinatra", 0.85},
	{"sidekiq", model.ServiceWorker, "sidekiq", 0.8},
	{"laravel/framework", model.ServiceBackend, "laravel", 0.9},
	{"symfony/framework-bundle", model.ServiceBackend, "symfony", 0.9},
	{"org.springframework.boot", model.ServiceBackend, "spring-boot", 0.9},
	{"github.com/gin-gonic/gin", model.ServiceBackend, "gin", 0.9},
	{"github.com/labstack/echo/v4", model.ServiceBackend, "echo", 0.9},
	{"github.com/gofiber/fiber/v2", model.ServiceBackend, "fiber", 0.9},
	{"github.com/go-chi/chi/v5", model.ServiceBackend, "chi", 0.85},
	{"github.com/gorilla/mux", model.ServiceBackend, "gorilla", 0.8},
	{"actix-web", model.ServiceBackend, "actix", 0.9},
	{"axum", model.ServiceBackend, "axum", 0.9},
	{"rocket", model.ServiceBackend, "rocket", 0.9},
}

// ManifestRule classifies a host service from its project's declared
// dependencies, which is the most direct statement of intent available: the
// developer wrote it down.
type ManifestRule struct{}

// Name implements Rule.
func (ManifestRule) Name() string { return "manifest" }

// Classify implements Rule.
func (ManifestRule) Classify(svc *model.Service, ctx *Context) []Signal {
	if ctx == nil || ctx.Project == nil {
		return nil
	}
	manifest := manifestName(ctx.Project.Manifest)
	var signals []Signal
	for _, entry := range manifestCatalog {
		if !ctx.Project.HasDependency(entry.pkg) {
			continue
		}
		signals = append(signals, Signal{
			Type:      entry.typ,
			Framework: entry.framework,
			Evidence: model.Configured("manifest",
				fmt.Sprintf("%s declares %s", manifest, entry.pkg), entry.confidence),
		})
	}
	if len(signals) > 0 && ctx.Project.Name != "" {
		signals[0].Name = ctx.Project.Name
	}
	return signals
}

func manifestName(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	if path == "" {
		return "project manifest"
	}
	return path
}

// commandPattern recognizes a service from how it was started.
type commandPattern struct {
	// tokens must all appear in the command line for the pattern to match.
	tokens     []string
	typ        model.ServiceType
	framework  string
	confidence float64
}

var commandCatalog = []commandPattern{
	{[]string{"next", "dev"}, model.ServiceFrontend, "next.js", 0.9},
	{[]string{"next", "start"}, model.ServiceFrontend, "next.js", 0.9},
	{[]string{"nuxt"}, model.ServiceFrontend, "nuxt", 0.85},
	{[]string{"vite"}, model.ServiceFrontend, "vite", 0.85},
	{[]string{"ng", "serve"}, model.ServiceFrontend, "angular", 0.9},
	{[]string{"webpack-dev-server"}, model.ServiceFrontend, "webpack", 0.85},
	{[]string{"storybook"}, model.ServiceDevServer, "storybook", 0.9},
	{[]string{"nodemon"}, model.ServiceBackend, "", 0.5},
	{[]string{"gunicorn"}, model.ServiceBackend, "gunicorn", 0.85},
	{[]string{"uvicorn"}, model.ServiceBackend, "uvicorn", 0.85},
	{[]string{"hypercorn"}, model.ServiceBackend, "hypercorn", 0.85},
	{[]string{"manage.py", "runserver"}, model.ServiceBackend, "django", 0.9},
	{[]string{"flask", "run"}, model.ServiceBackend, "flask", 0.9},
	{[]string{"celery", "worker"}, model.ServiceWorker, "celery", 0.9},
	{[]string{"celery", "beat"}, model.ServiceScheduler, "celery", 0.9},
	{[]string{"rq", "worker"}, model.ServiceWorker, "rq", 0.9},
	{[]string{"sidekiq"}, model.ServiceWorker, "sidekiq", 0.9},
	{[]string{"rails", "server"}, model.ServiceBackend, "rails", 0.9},
	{[]string{"puma"}, model.ServiceBackend, "puma", 0.8},
	{[]string{"artisan", "serve"}, model.ServiceBackend, "laravel", 0.9},
	{[]string{"php-fpm"}, model.ServiceBackend, "php-fpm", 0.85},
	{[]string{"air"}, model.ServiceBackend, "air", 0.6},
	{[]string{"jest"}, model.ServiceTool, "jest", 0.7},
	{[]string{"esbuild"}, model.ServiceTool, "esbuild", 0.6},
	{[]string{"tsc", "--watch"}, model.ServiceTool, "typescript", 0.7},
}

// CommandRule classifies a service from its command line.
type CommandRule struct{}

// Name implements Rule.
func (CommandRule) Name() string { return "command" }

// Classify implements Rule.
func (CommandRule) Classify(svc *model.Service, _ *Context) []Signal {
	command := commandOf(svc)
	if command == "" {
		return nil
	}
	lower := strings.ToLower(command)
	var signals []Signal
	for _, pattern := range commandCatalog {
		if !containsAll(lower, pattern.tokens) {
			continue
		}
		signals = append(signals, Signal{
			Type:      pattern.typ,
			Framework: pattern.framework,
			Evidence: model.Observed("command",
				fmt.Sprintf("command line contains %q", strings.Join(pattern.tokens, " ")), pattern.confidence),
		})
	}
	return signals
}

func commandOf(svc *model.Service) string {
	if svc.Process != nil && svc.Process.Command != "" {
		return svc.Process.Command
	}
	if svc.Container != nil {
		return svc.Container.Command
	}
	return ""
}

func containsAll(haystack string, tokens []string) bool {
	for _, t := range tokens {
		if !strings.Contains(haystack, t) {
			return false
		}
	}
	return true
}

// portCatalog is the last resort. Its confidence is deliberately low: a port
// number is a convention, not an observation, and DevMap exists partly because
// tools that treat 3000 as proof of a frontend are wrong often enough to
// matter.
var portCatalog = map[int]knownImage{
	5432:  {model.ServiceDatabase, "postgres", "postgresql"},
	3306:  {model.ServiceDatabase, "mysql", "mysql"},
	27017: {model.ServiceDatabase, "mongo", "mongodb"},
	6379:  {model.ServiceCache, "redis", "redis"},
	11211: {model.ServiceCache, "memcached", "memcached"},
	5672:  {model.ServiceQueue, "rabbitmq", "amqp"},
	15672: {model.ServiceQueue, "rabbitmq", "amqp"},
	9092:  {model.ServiceQueue, "kafka", "kafka"},
	9200:  {model.ServiceSearch, "elasticsearch", "elasticsearch"},
	7700:  {model.ServiceSearch, "meilisearch", "meilisearch"},
	9000:  {model.ServiceStorage, "minio", "s3"},
	1025:  {model.ServiceMail, "smtp", "smtp"},
	8025:  {model.ServiceMail, "mail-ui", "http"},
	9090:  {model.ServiceMonitor, "prometheus", "prometheus"},
	3001:  {model.ServiceFrontend, "", ""},
	3000:  {model.ServiceFrontend, "", ""},
	5173:  {model.ServiceFrontend, "", ""},
	4200:  {model.ServiceFrontend, "", ""},
	8080:  {model.ServiceBackend, "", ""},
	8000:  {model.ServiceBackend, "", ""},
	5000:  {model.ServiceBackend, "", ""},
	4000:  {model.ServiceBackend, "", ""},
}

// PortRule classifies from well-known port numbers.
type PortRule struct{}

// Name implements Rule.
func (PortRule) Name() string { return "port" }

// Classify implements Rule.
func (PortRule) Classify(svc *model.Service, _ *Context) []Signal {
	var signals []Signal
	for _, port := range svc.Ports() {
		entry, ok := portCatalog[port]
		if !ok {
			continue
		}
		// Infrastructure ports are conventional enough to be worth more than
		// application ports, where 3000 and 8080 are chosen by habit.
		confidence := 0.35
		if entry.Type.Infrastructure() {
			confidence = 0.55
		}
		signal := Signal{
			Type: entry.Type,
			Evidence: model.Guessed("port",
				fmt.Sprintf("port %d is conventionally %s", port, entry.Type.Display()), confidence),
		}
		if entry.Framework != "" {
			signal.Framework = entry.Framework
		}
		signals = append(signals, signal)
	}
	return signals
}

// ConnectionRule classifies a service from the company it keeps. Something
// that opens connections to a database and a cache is doing the work of a
// backend, whatever it was written in.
type ConnectionRule struct{}

// Name implements Rule.
func (ConnectionRule) Name() string { return "connections" }

// Classify implements Rule.
func (ConnectionRule) Classify(svc *model.Service, ctx *Context) []Signal {
	if ctx == nil || ctx.Snapshot == nil || len(svc.Connections) == 0 {
		return nil
	}
	backing := map[model.ServiceType]bool{}
	for _, conn := range svc.Connections {
		for _, peer := range ctx.Snapshot.ServicesOnPort(conn.Remote.Port) {
			if peer.ID == svc.ID {
				continue
			}
			if peer.Type.Infrastructure() {
				backing[peer.Type] = true
			}
		}
	}
	if len(backing) == 0 {
		return nil
	}
	kinds := make([]string, 0, len(backing))
	for t := range backing {
		kinds = append(kinds, t.Display())
	}
	sortStrings(kinds)
	return []Signal{{
		Type: model.ServiceBackend,
		Evidence: model.Inferred("connections",
			fmt.Sprintf("connects to local %s", strings.Join(kinds, " and ")), 0.6),
	}}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

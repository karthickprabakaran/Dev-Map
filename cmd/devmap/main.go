// Command devmap discovers and explains the runtime topology of the local
// machine.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/karthickprabakaran/devmap/internal/cli"
)

// version is overridden at build time with -ldflags "-X main.version=..."
var version = "dev"

func main() {
	os.Exit(run())
}

// run exists so that the signal handler is torn down before os.Exit, which
// would otherwise skip every deferred call.
func run() int {
	cli.SetVersion(version)

	// Ctrl-C cancels discovery and ends watch mode cleanly rather than
	// leaving a half-drawn frame on the terminal.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

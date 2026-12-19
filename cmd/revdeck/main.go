// Command revdeck shows a live view of open Forgejo and GitHub pull requests.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/flubbes/revdeck/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

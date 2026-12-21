package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/tonymet/gstratus/internal/cli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	code := cli.Execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, nil)
	os.Exit(code)
}

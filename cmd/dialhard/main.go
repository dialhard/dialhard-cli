package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/dialhard/dialhard-cli/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	app := cli.NewApp()
	os.Exit(app.Run(ctx, os.Args[1:]))
}

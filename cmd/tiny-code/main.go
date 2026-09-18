package main

import (
	"context"
	"fmt"
	"os"

	"tiny-code/internal/app"
	"tiny-code/internal/cli"
	"tiny-code/internal/tui"
	"tiny-code/pkg/types"
)

func main() {
	opts, err := cli.Parse(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if opts.Help {
		cli.PrintHelp()
		return
	}
	if opts.Version {
		fmt.Println(types.Version)
		return
	}
	configPath := cli.ResolveConfigPath(opts.ConfigPath, opts.Workdir)
	runtime, err := app.Bootstrap(context.Background(), configPath, cli.OverridesFromOptions(opts))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer runtime.Close()
	if err := tui.Run(context.Background(), runtime.Agent, runtime.Manager, runtime.Store, runtime.Files, runtime.Session, runtime.Config, runtime.Todos); err != nil {
		runtime.Close() // os.Exit skips deferred calls
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

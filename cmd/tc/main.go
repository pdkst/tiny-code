package main

import (
	"context"
	"fmt"
	"os"

	"tinycode/internal/acp"
	"tinycode/internal/app"
	"tinycode/internal/cli"
	"tinycode/internal/tui"
	"tinycode/pkg/types"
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
	if opts.ACP {
		// ACP mode speaks ndjson JSON-RPC on stdio; stdout is protocol-only.
		if err := acp.Run(context.Background(), runtime); err != nil {
			runtime.Close()
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := tui.Run(context.Background(), runtime.Agent, runtime.Manager, runtime.Store, runtime.Files, runtime.Session, runtime.Config, runtime.Todos); err != nil {
		runtime.Close() // os.Exit skips deferred calls
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

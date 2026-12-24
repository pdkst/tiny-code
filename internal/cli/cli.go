package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"tinycode/internal/config"
)

type Options struct {
	ConfigPath string
	Workdir    string
	Mode       string
	ACP        bool
	Version    bool
	Help       bool
}

func Parse(args []string) (Options, error) {
	fs := flag.NewFlagSet("tinycode", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	var opts Options
	cwd, err := os.Getwd()
	if err != nil {
		return opts, err
	}
	defaultConfig := filepath.Join(cwd, "configs", "config.json")
	fs.StringVar(&opts.ConfigPath, "config", defaultConfig, "path to config file")
	fs.StringVar(&opts.Workdir, "workdir", cwd, "workspace directory")
	fs.StringVar(&opts.Mode, "mode", "", "permission mode")
	fs.BoolVar(&opts.ACP, "acp", false, "run as an ACP (Agent Client Protocol) agent over stdio")
	fs.BoolVar(&opts.Version, "version", false, "show version")
	fs.BoolVar(&opts.Help, "help", false, "show help")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	return opts, nil
}

func PrintHelp() {
	fmt.Println("tinycode")
	fmt.Println("  --config <path>   path to JSON config")
	fmt.Println("  --workdir <path>  workspace root")
	fmt.Println("  --mode <mode>     read-only|write|plan|unrestricted")
	fmt.Println("  --acp             run as ACP agent (stdio JSON-RPC, e.g. for Zed)")
	fmt.Println("  --version         show version")
	fmt.Println("  --help            show help")
}

func OverridesFromOptions(opts Options) config.Overrides {
	return config.Overrides{Workdir: opts.Workdir, Mode: opts.Mode}
}

package acp

import (
	"context"
	"fmt"
	"os"

	"tinycode/internal/app"
)

// Run serves one ACP session on stdio and blocks until the client closes the
// stream. stdout is reserved for protocol frames — the runtime logger writes
// to the log file only, and any human-readable chatter goes to stderr.
func Run(ctx context.Context, rt *app.Runtime) error {
	fmt.Fprintf(os.Stderr, "tinycode ACP listening (model=%s mode=%s workspace=%s)\n",
		rt.Session.Model, rt.Session.Mode, rt.Config.Workspace.Root)
	server := NewServer(os.Stdin, os.Stdout, ServerDeps{
		Runner:  rt.Agent,
		Manager: rt.Manager,
		Applier: rt.Files,
		Checker: rt.Checker,
		State:   rt.Session,
		Todos:   rt.Todos,
	})
	server.Serve()
	return nil
}

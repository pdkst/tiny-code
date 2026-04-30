package slash

import (
	"fmt"
	"strings"

	"tiny-code/internal/safety"
	"tiny-code/internal/session"
)

type Result struct {
	Handled bool
	Output  string
	Exit    bool
}

func Handle(input string, state *session.State) Result {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return Result{}
	}
	switch trimmed {
	case "/help":
		return Result{Handled: true, Output: "/help /clear /exit /model /mode /tools /history"}
	case "/clear":
		state.Clear()
		return Result{Handled: true, Output: "session cleared"}
	case "/exit":
		return Result{Handled: true, Output: "bye", Exit: true}
	case "/model":
		return Result{Handled: true, Output: fmt.Sprintf("model: %s", state.Model)}
	case "/mode":
		return Result{Handled: true, Output: fmt.Sprintf("mode: %s", state.Mode)}
	case "/tools":
		return Result{Handled: true, Output: "tools: read_file list_files glob_files search_text write_file edit_file run_shell subAgent"}
	case "/history":
		messages := state.Last(10)
		lines := make([]string, 0, len(messages))
		for _, msg := range messages {
			lines = append(lines, fmt.Sprintf("%s: %s", msg.Role, msg.Content))
		}
		if len(lines) == 0 {
			return Result{Handled: true, Output: "history is empty"}
		}
		return Result{Handled: true, Output: strings.Join(lines, "\n")}
	default:
		if strings.HasPrefix(trimmed, "/mode ") {
			mode := strings.TrimSpace(strings.TrimPrefix(trimmed, "/mode "))
			parsed := safety.ParseMode(mode)
			state.Mode = string(parsed)
			return Result{Handled: true, Output: fmt.Sprintf("mode switched to %s", parsed)}
		}
		return Result{Handled: true, Output: fmt.Sprintf("unknown command: %s", trimmed)}
	}
}

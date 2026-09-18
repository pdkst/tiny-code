package slash

// initPrompt is submitted through the agent when the user runs /init: the
// model analyzes the codebase and writes AGENTS.md with its file tools.
const initPrompt = `Analyze this codebase and create or improve AGENTS.md at the project root — the instruction file AI coding agents read before working here.

1. If AGENTS.md already exists, read it first and improve it (fix anything outdated, add what is missing); otherwise create a new one.
2. Verify facts in the repo before writing them down: build/test/lint/format commands (Makefile, package.json, go.mod, CI configs, scripts/), project layout, key conventions, config/env setup, and hard rules (e.g. never commit secrets).
3. Write the file with the write_file tool. Keep it concise and factual — omit anything you could not verify from the repo.

Write the document in the primary language of the repo's existing docs and comments; fall back to English when mixed or unclear.`

// InitCommand kicks off AGENTS.md generation via the agent.
type InitCommand struct{}

func (c *InitCommand) Name() string  { return "/init" }
func (c *InitCommand) Usage() string { return "/init" }
func (c *InitCommand) Description() string {
	return "分析代码库并生成/改进 AGENTS.md（需 write 模式）"
}
func (c *InitCommand) Aliases() []string { return nil }
func (c *InitCommand) Match(input string) bool {
	return matchName(input, "/init")
}

func (c *InitCommand) Handle(input string) Result {
	return Result{
		Handled: true,
		Action:  ActionSubmitPrompt,
		Data:    initPrompt,
		Effect: func(ctx EffectContext) Result {
			// Writing AGENTS.md needs write permission; warn up front instead
			// of letting the agent fail on a denied write.
			if mode := ctx.Mode(); mode == "read" || mode == "plan" {
				return Result{Output: "note: current mode is " + mode + " — switch with /mode write so AGENTS.md can be saved"}
			}
			return Result{}
		},
	}
}

func (c *InitCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *InitCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

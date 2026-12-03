package main

import (
	"opentracker/cmd"

	// Register providers.
	_ "opentracker/internal/provider/antigravity"
	_ "opentracker/internal/provider/claude"
	_ "opentracker/internal/provider/cliproxyapi"
	_ "opentracker/internal/provider/codex"
	_ "opentracker/internal/provider/copilot"
	_ "opentracker/internal/provider/cursor"
	_ "opentracker/internal/provider/deepseek"
	_ "opentracker/internal/provider/kimi"
	_ "opentracker/internal/provider/opencode"
	_ "opentracker/internal/provider/openrouter"
	_ "opentracker/internal/provider/zai"
)

var version = "dev"

func main() {
	cmd.SetVersion(version)
	cmd.SetupProviderHelp()
	cmd.Execute()
}

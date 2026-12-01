package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mcpserver"
	"github.com/treeleaves30760/pairmux/internal/version"
)

// cmdMCP starts the newline-delimited MCP stdio transport. Once serving begins,
// stdout belongs exclusively to JSON-RPC; startup and transport failures are
// therefore reported on stderr rather than through a pairmux.v1 envelope.
func (c *Ctx) cmdMCP(args []string) int {
	if len(args) != 1 || args[0] != "serve" {
		return c.usage("pairmux mcp serve", "serve is the only supported MCP transport command")
	}
	executable, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "pairmux mcp: resolve executable: %v\n", err)
		return 1
	}
	// One peek --diff baseline per connected agent: every tool call is a fresh
	// pairmux process, so without an identity of its own an MCP client would
	// share the "default" baseline with whoever else peeks without one.
	if os.Getenv(PeekAsEnv) == "" {
		_ = os.Setenv(PeekAsEnv, fmt.Sprintf("mcp-%d-%d", os.Getpid(), time.Now().Unix()))
	}
	server := mcpserver.New(
		mcpserver.SubprocessExecutor{Path: executable},
		c.Mux.SocketName(),
		version.Version,
		os.Stderr,
	)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := server.Serve(ctx, os.Stdin, c.Stdout); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "pairmux mcp: %v\n", err)
		return 1
	}
	return 0
}

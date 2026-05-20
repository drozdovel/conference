// Command mcp runs the Conference MCP server: a thin, stdio-based proxy that
// exposes the company-admin HTTP API to MCP clients such as Claude Code. Every
// tool forwards to the versioned /api/v1 surface, authenticated by a
// long-lived API token taken from the environment (see NewClient).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "conference-mcp:", err)
		os.Exit(1)
	}
}

func run() error {
	client, err := NewClient()
	if err != nil {
		return err
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "conference",
		Title:   "Conference admin",
		Version: "1.0.0",
	}, nil)

	registerCompanyTools(server, client)
	registerUserTools(server, client)
	registerRoomTools(server, client)
	registerSessionTools(server, client)
	registerRecordingTools(server, client)
	registerParticipantTools(server, client)
	registerTokenTools(server, client)

	// Serve over stdio until the client disconnects or the process is signalled.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

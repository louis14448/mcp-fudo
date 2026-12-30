package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

func main() {
	configPath := flag.String("config", "config.yml", "path of the configuration file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	setupLogger(cfg.LogLevel)

	limits, err := tools.LimitsFromEnv(os.Getenv)
	if err != nil {
		slog.Error("read limits", "error", err)
		os.Exit(1)
	}

	client := fudo.New(
		cfg.Fudo.BaseURL,
		cfg.Fudo.Login,
		cfg.Fudo.Password,
		time.Duration(cfg.HTTP.TimeoutSeconds)*time.Second,
		fudo.WithRetry(cfg.HTTP.MaxRetries, time.Duration(cfg.HTTP.RetryBudgetSeconds)*time.Second),
	)

	defs := tools.All(client)
	s := newServer(defs, limits)

	slog.Info("starting MCP server", "transport", "stdio", "tools", len(defs))
	if err := server.ServeStdio(s); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

// newServer registers the tools, under the optional limits.
func newServer(defs []tools.Definition, limits tools.Limits) *server.MCPServer {
	s := server.NewMCPServer("mcp-fudo", "1.0.0", server.WithToolCapabilities(false))
	for _, def := range tools.Limit(defs, limits) {
		opts := []mcp.ToolOption{mcp.WithDescription(def.Description)}
		for _, p := range def.Params {
			if p.Required {
				opts = append(opts, mcp.WithString(p.Name, mcp.Required(), mcp.Description(p.Description)))
			} else {
				opts = append(opts, mcp.WithString(p.Name, mcp.Description(p.Description)))
			}
		}
		tool := mcp.NewTool(def.Name, opts...)
		if limits.MaxResultChars > 0 {
			// Claude Code replaces a result above about 50,000 characters by a
			// short preview and saves the whole result to disk, unless the tool
			// declares a higher limit.
			tool.Meta = mcp.NewMetaFromMap(map[string]any{"anthropic/maxResultSizeChars": limits.MaxResultChars})
		}
		s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args, _ := req.Params.Arguments.(map[string]any)
			if args == nil {
				args = map[string]any{}
			}
			result, err := def.Handler(ctx, args)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return mcp.NewToolResultText(result), nil
		})
	}
	return s
}

func setupLogger(level string) {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: l})))
}

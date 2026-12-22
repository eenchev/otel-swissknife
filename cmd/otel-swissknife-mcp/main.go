// Command otel-swissknife-mcp is the MCP server of otel-swissknife. It gives
// an AI agent tools to inspect and change a running otel-swissknife proxy.
// It serves streamable HTTP (default) or stdio (--stdio).
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

var version = "dev"

// The environment variables of the tool lists. The flags replace them.
const (
	envAllow = "OSK_MCP_TOOLS_ALLOW"
	envDeny  = "OSK_MCP_TOOLS_DENY"
)

// jsonLogs is set when the logs are JSON: the last error is then too.
var jsonLogs bool

func main() {
	if err := run(os.Args[1:]); err != nil {
		if jsonLogs {
			slog.Error("otel-swissknife-mcp stopped", "err", err)
		} else {
			fmt.Fprintln(os.Stderr, "otel-swissknife-mcp:", err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("otel-swissknife-mcp", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file (YAML)")
	stdio := fs.Bool("stdio", false, "serve one client on stdin and stdout instead of HTTP")
	listen := fs.String("listen", "", "HTTP listen address (default "+mcpserver.DefaultListen+")")
	proxy := fs.String("proxy-url", "", "the otel-swissknife UI address (default "+mcpserver.DefaultProxy+")")
	readOnly := fs.Bool("read-only", false, "remove the tools that change the proxy")
	allow := fs.String("tools-allow", os.Getenv(envAllow),
		"keep only these tools or groups, comma-separated (env "+envAllow+")")
	deny := fs.String("tools-deny", os.Getenv(envDeny), "remove these tools or groups, comma-separated (env "+envDeny+")")
	logLevel := fs.String("log-level", "", "own log level: debug, info, warn or error (default info)")
	logFormat := fs.String("log-format", "", "own log format: text or json (default text)")
	listTools := fs.Bool("list-tools", false, "print the tools that the config keeps, with their groups, and stop")
	showVersion := fs.Bool("version", false, "print the version")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	cfg, err := mcpserver.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *proxy != "" {
		cfg.Proxy.URL = *proxy
	}
	cfg.Logs.Level, cfg.Logs.Format = cmp.Or(*logLevel, cfg.Logs.Level), cmp.Or(*logFormat, cfg.Logs.Format)
	cfg.ReadOnly = cfg.ReadOnly || *readOnly
	if l := mcpserver.SplitList(*allow); l != nil {
		cfg.Tools.Allow = l
	}
	if l := mcpserver.SplitList(*deny); l != nil {
		cfg.Tools.Deny = l
	}
	if *listTools {
		return printTools(cfg)
	}
	// Logs go to stderr: with --stdio, stdout is the protocol.
	logger, err := cfg.Logs.Logger(os.Stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)
	jsonLogs = strings.EqualFold(cfg.Logs.Format, "json")
	if err := cfg.Validate(*stdio); err != nil {
		return err
	}
	srv, err := mcpserver.New(cfg, version)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *stdio {
		return srv.RunStdio(ctx)
	}
	return serve(ctx, cfg, srv)
}

func printTools(cfg mcpserver.Config) error {
	lines, err := mcpserver.ToolList(cfg)
	if err != nil {
		return err
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	return nil
}

func serve(ctx context.Context, cfg mcpserver.Config, srv *mcpserver.Server) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return err
	}
	if cfg.TLS != nil {
		tc, err := cfg.TLS.ServerConfig()
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("tls: %w", err)
		}
		ln = tls.NewListener(ln, tc)
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	slog.InfoContext(ctx, "otel-swissknife-mcp started", "version", version, "listen", ln.Addr().String(),
		"path", cfg.Path, "proxy", cfg.Proxy.URL, "read_only", cfg.ReadOnly, "tools", len(srv.Tools()))
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

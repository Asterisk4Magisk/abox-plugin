// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

// Command sudoku-plugin is the AsteriskBOX protocol plugin for Sudoku
// (https://github.com/SUDOKU-ASCII/sudoku). The core starts it with a config
// file, then forwards each outbound's TCP and UDP to its loopback SOCKS5
// listener; the plugin carries them to the corresponding Sudoku server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("sudoku-plugin", flag.ContinueOnError)
	configPath := flags.String("c", "", "config file")
	showVersion := flags.Bool("version", false, "print version and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		printVersion()
		return 0
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "sudoku-plugin: missing -c config")
		return 2
	}
	configs, err := loadConfigs(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sudoku-plugin:", err)
		return 1
	}
	// The HTTPMask WebSocket transport honours proxy variables; a plugin
	// must reach the server only through its own dialer.
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
		_ = os.Unsetenv(name)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err = serve(ctx, configs); err != nil {
		fmt.Fprintln(os.Stderr, "sudoku-plugin:", err)
		return 1
	}
	return 0
}

// serve binds every listener before starting the clients and their mux sessions.
func serve(ctx context.Context, configs []*Config) error {
	ctx, cancel := context.WithCancel(ctx)
	servers := make([]*socksServer, 0, len(configs))
	var listenerLoops sync.WaitGroup
	defer func() {
		cancel()
		for _, server := range servers {
			_ = server.Close()
		}
		listenerLoops.Wait()
		for _, server := range servers {
			_ = server.client.Close()
		}
	}()
	for index, config := range configs {
		level, _ := parseLogLevel(config.LogLevel)
		logger := newLogger(level)
		client, err := newClient(config, logger)
		if err != nil {
			return fmt.Errorf("node %d: %w", index+1, err)
		}
		server, err := listenSocks(ctx, config.Listen, client, logger)
		if err != nil {
			_ = client.Close()
			return fmt.Errorf("node %d: %w", index+1, err)
		}
		servers = append(servers, server)
	}
	errs := make(chan error, len(servers))
	for _, server := range servers {
		server.client.start(ctx)
		server.logger.Info("socks listening on ", server.Addr(), ", server ", server.client.base.ServerAddress)
		listenerLoops.Go(func() { errs <- server.serve() })
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-errs:
		return err
	}
}

func printVersion() {
	fmt.Println("sudoku-plugin", version)
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	fmt.Println(info.GoVersion)
	for _, module := range info.Deps {
		if module.Path != "github.com/sagernet/sing-box" {
			continue
		}
		if module.Replace != nil {
			module = module.Replace
		}
		fmt.Println(module.Path, module.Version)
	}
}

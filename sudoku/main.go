// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

// Command sudoku-plugin is the AsteriskBOX protocol plugin for Sudoku
// (https://github.com/SUDOKU-ASCII/sudoku). The core starts it with a config
// file, then forwards one outbound's TCP and UDP to its loopback SOCKS5
// listener; the plugin carries them to the Sudoku server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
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
	config, err := loadConfig(*configPath)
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
	if err = serve(ctx, config); err != nil {
		fmt.Fprintln(os.Stderr, "sudoku-plugin:", err)
		return 1
	}
	return 0
}

// serve runs until ctx ends or the listener fails.
func serve(ctx context.Context, config *Config) error {
	level, _ := parseLogLevel(config.LogLevel)
	logger := newLogger(level)
	client, err := newClient(config, logger)
	if err != nil {
		return err
	}
	defer client.Close()
	server, err := listenSocks(ctx, config.Listen, client, logger)
	if err != nil {
		return err
	}
	client.start(ctx)
	logger.Info("socks listening on ", server.Addr(), ", server ", client.base.ServerAddress)

	errs := make(chan error, 1)
	go func() { errs <- server.serve() }()
	select {
	case <-ctx.Done():
		_ = server.Close()
		<-errs
		return nil
	case err = <-errs:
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

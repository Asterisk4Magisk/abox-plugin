// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

// Command vless-plugin is the AsteriskBOX VLESS plugin built on Xray-core.
// The core starts it with a config file, then forwards one vless outbound's
// TCP and UDP to its loopback SOCKS5 listener; Xray carries them to the
// server. AsteriskBOX uses it when VLESS is switched to the Xray plugin.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	core "github.com/xtls/xray-core/core"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("vless-plugin", flag.ContinueOnError)
	configPath := flags.String("c", "", "config file")
	showVersion := flags.Bool("version", false, "print version and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Printf("vless-plugin %s (Xray-core %s)\n", version, core.Version())
		return 0
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "vless-plugin: missing -c config")
		return 2
	}
	config, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "vless-plugin:", err)
		return 1
	}
	// Xray's HTTP-based transports honour proxy variables; the plugin must
	// reach the server only through its own dialer.
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
		_ = os.Unsetenv(name)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	instance, err := newInstance(config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "vless-plugin:", err)
		return 1
	}
	<-ctx.Done()
	_ = instance.Close()
	return 0
}

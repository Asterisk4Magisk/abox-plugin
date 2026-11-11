// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"net"
	"strconv"
	"strings"

	sudokut "github.com/sagernet/sing-box/transport/sudoku"
	sudokuo "github.com/sagernet/sing-box/transport/sudoku/obfs/sudoku"
)

// buildProtocolConfig turns outbound options into the client protocol
// config, following protocol/sudoku/outbound.go of sudoku-sing-box so a node
// behaves the same in the plugin as in that core.
func buildProtocolConfig(options *OutboundOptions) (sudokut.ProtocolConfig, error) {
	defaults := sudokut.DefaultConfig()
	paddingMin, paddingMax := resolvePadding(defaults.PaddingMin, defaults.PaddingMax, options.PaddingMin, options.PaddingMax)
	config := sudokut.ProtocolConfig{
		ServerAddress:      net.JoinHostPort(options.Server, strconv.Itoa(int(options.ServerPort))),
		Key:                options.Key,
		AEADMethod:         defaults.AEADMethod,
		PaddingMin:         paddingMin,
		PaddingMax:         paddingMax,
		EnablePureDownlink: resolveBool(defaults.EnablePureDownlink, options.EnablePureDownlink),
		Multiplex:          resolveMultiplex(defaults.Multiplex, options.Multiplex, options.HTTPMaskMultiplex),
		DisableHTTPMask:    options.DisableHTTPMask,
		HTTPMaskMode:       resolveHTTPMaskMode(defaults.HTTPMaskMode, options.HTTPMaskMode, options.HTTPMaskStrategy),
		HTTPMaskTLSEnabled: options.HTTPMaskTLS,
		HTTPMaskMultiplex:  options.HTTPMaskMultiplex,
		HTTPMaskHost:       options.HTTPMaskHost,
		HTTPMaskPathRoot:   options.HTTPMaskPathRoot,
	}
	if options.AEADMethod != "" {
		config.AEADMethod = options.AEADMethod
	}
	tables, err := buildClientTables(config.Key, options.ASCII, options.CustomTable, options.CustomTables)
	if err != nil {
		return sudokut.ProtocolConfig{}, err
	}
	if len(tables) == 1 {
		config.Table = tables[0]
	} else {
		config.Tables = tables
	}
	// The per-connection target is filled in later; check everything else now.
	if err = config.Validate(); err != nil {
		return sudokut.ProtocolConfig{}, err
	}
	return config, nil
}

func resolvePadding(defaultMin, defaultMax int, minOption, maxOption *int) (minimum, maximum int) {
	minimum, maximum = defaultMin, defaultMax
	if minOption != nil {
		minimum = *minOption
	}
	if maxOption != nil {
		maximum = *maxOption
	}
	if minOption == nil && maxOption != nil && maximum < minimum {
		minimum = maximum
	}
	if maxOption == nil && minOption != nil && maximum < minimum {
		maximum = minimum
	}
	return minimum, maximum
}

func resolveBool(defaultValue bool, option *bool) bool {
	if option != nil {
		return *option
	}
	return defaultValue
}

func resolveHTTPMaskMode(defaultMode, mode, strategy string) string {
	if mode != "" {
		return mode
	}
	if strings.EqualFold(strings.TrimSpace(strategy), "websocket") {
		return "ws"
	}
	return defaultMode
}

func resolveMultiplex(defaultMode, topLevel, legacy string) string {
	for _, mode := range []string{legacy, topLevel, defaultMode} {
		if mode = strings.TrimSpace(mode); mode != "" {
			return strings.ToLower(mode)
		}
	}
	return "off"
}

func resolveTableType(ascii string) string {
	if value := strings.TrimSpace(ascii); value != "" {
		return value
	}
	return "prefer_ascii"
}

// buildClientTables is buildProtocolTables(..., clientSeed=true) of
// sudoku-sing-box: a client seeds its tables from the public key it recovers
// out of the private key.
func buildClientTables(key, ascii, customTable string, customTables []string) ([]*sudokuo.Table, error) {
	patterns := customTables
	if len(patterns) == 0 && strings.TrimSpace(customTable) != "" {
		patterns = []string{strings.TrimSpace(customTable)}
	}
	return sudokut.NewTablesWithCustomPatterns(sudokut.ClientAEADSeed(key), resolveTableType(ascii), "", patterns)
}

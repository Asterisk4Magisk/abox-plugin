// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import sudokut "github.com/metacubex/mihomo/transport/sudoku"

// buildProtocolConfig translates a v1 node to Mihomo's transport options.
func buildProtocolConfig(options *OutboundOptions) (sudokut.ProtocolConfig, error) {
	config := *sudokut.DefaultConfig()
	config.ServerAddress = options.address()
	config.Key = options.Key
	config.PaddingRate = options.PaddingRate
	config.EnablePureDownlink = sudokut.DerefBool(options.EnablePureDownlink, config.EnablePureDownlink)
	config.DisableHTTPMask = options.HTTPMask.Disable
	config.HTTPMaskTLSEnabled = options.HTTPMask.TLS
	config.HTTPMaskHost = options.HTTPMask.Host
	config.HTTPMaskPathRoot = options.HTTPMask.PathRoot
	if options.HTTPMask.Mode != "" {
		config.HTTPMaskMode = options.HTTPMask.Mode
	}
	if options.Multiplex != "" {
		config.Multiplex = options.Multiplex
	}
	if options.AEADMethod != "" {
		config.AEADMethod = options.AEADMethod
	}
	tables, err := sudokut.NewClientTablesWithCustomPatterns(
		sudokut.ClientAEADSeed(config.Key), options.ASCII, "", options.CustomTables,
	)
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

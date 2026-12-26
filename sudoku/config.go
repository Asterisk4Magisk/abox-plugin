// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
)

// Config is the file the app writes for one plugin process.
type Config struct {
	// Listen is the loopback SOCKS5 address the core connects to.
	Listen string `json:"listen"`
	// Dial, when set, replaces the TCP and UDP address of every server connection
	// (the core's loopback mapping inbound). Host header, SNI and the Sudoku
	// handshake still use the real server from Outbound.
	Dial string `json:"dial,omitempty"`
	// ProtectPath is the core's protect socket; every server socket is handed
	// to it before connect so it bypasses the VPN.
	ProtectPath string `json:"protect_path,omitempty"`
	// LogLevel is one of debug, info, warn, error, silent. Default warn.
	LogLevel string `json:"log_level,omitempty"`
	// Outbound describes one Sudoku proxy. A server_key selects v2.
	Outbound OutboundOptions `json:"outbound"`
}

type HTTPMaskOptions struct {
	Disable  bool   `json:"disable"`
	Mode     string `json:"mode,omitempty"`
	TLS      bool   `json:"tls,omitempty"`
	Host     string `json:"host,omitempty"`
	PathRoot string `json:"path_root,omitempty"`
}

type ReverseOptions struct {
	Routes []json.RawMessage `json:"routes,omitempty"`
}

type HTTPHTOptions struct {
	Enable bool   `json:"enable"`
	Host   string `json:"host,omitempty"`
}

// A server_key selects v2, where key is the user private key.
type OutboundOptions struct {
	Server             string          `json:"server"`
	ServerPort         uint16          `json:"server_port"`
	Key                string          `json:"key"`
	ServerKey          string          `json:"server_key,omitempty"`
	UDPMode            string          `json:"udp_mode,omitempty"`
	Conns              int             `json:"conns,omitempty"`
	HTTPHT             HTTPHTOptions   `json:"httpht,omitempty"`
	PaddingRate        float64         `json:"padding_rate,omitempty"`
	AEADMethod         string          `json:"aead,omitempty"`
	ASCII              string          `json:"ascii,omitempty"`
	CustomTables       []string        `json:"custom_tables,omitempty"`
	EnablePureDownlink *bool           `json:"enable_pure_downlink,omitempty"`
	Multiplex          string          `json:"multiplex,omitempty"`
	HTTPMask           HTTPMaskOptions `json:"httpmask,omitempty"`
	Reverse            ReverseOptions  `json:"reverse,omitempty"`
}

func loadConfigs(path string) ([]*Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var document struct {
		Proxies []json.RawMessage `json:"proxies"`
	}
	if err := json.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if len(document.Proxies) == 0 {
		return nil, errors.New("config: proxies must contain at least one entry")
	}
	configs := make([]*Config, 0, len(document.Proxies))
	for index, node := range document.Proxies {
		config, err := parseConfig(node)
		if err != nil {
			return nil, fmt.Errorf("node %d: %w", index+1, err)
		}
		configs = append(configs, config)
	}
	return configs, nil
}

func parseConfig(content []byte) (*Config, error) {
	var config Config
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := config.validate(); err != nil {
		return nil, err
	}
	return &config, nil
}

func (c *Config) validate() error {
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("invalid listen %q: %w", c.Listen, err)
	}
	if c.Dial != "" {
		if _, _, err := net.SplitHostPort(c.Dial); err != nil {
			return fmt.Errorf("invalid dial %q: %w", c.Dial, err)
		}
	}
	if _, err := parseLogLevel(c.LogLevel); err != nil {
		return err
	}
	outbound := &c.Outbound
	if outbound.Server == "" {
		return errors.New("missing outbound.server")
	}
	if outbound.ServerPort == 0 {
		return errors.New("missing outbound.server_port")
	}
	if outbound.Key == "" {
		return errors.New("missing outbound.key")
	}
	if outbound.ServerKey == "" && (outbound.UDPMode != "" || outbound.Conns != 0 || outbound.HTTPHT.Enable) {
		return errors.New("missing outbound.server_key for Sudoku v2")
	}
	if outbound.PaddingRate < 0 || outbound.PaddingRate > 1 {
		return errors.New("outbound.padding_rate must be in [0, 1]")
	}
	// A reverse client publishes local services through the server; a SOCKS
	// hand-off has nothing to publish, so refuse instead of dropping it.
	if len(outbound.Reverse.Routes) > 0 {
		return errors.New("outbound.reverse is not supported by the plugin")
	}
	return nil
}

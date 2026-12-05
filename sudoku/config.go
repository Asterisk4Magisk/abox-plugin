// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
)

// Config is the file the app writes for one plugin process.
type Config struct {
	// Listen is the loopback SOCKS5 address the core connects to.
	Listen string `json:"listen"`
	// Dial, when set, replaces the TCP address of every server connection
	// (the core's loopback mapping inbound). Host header, SNI and the Sudoku
	// handshake still use the real server from Outbound.
	Dial string `json:"dial,omitempty"`
	// ProtectPath is the core's protect socket; every server socket is handed
	// to it before connect so it bypasses the VPN.
	ProtectPath string `json:"protect_path,omitempty"`
	// LogLevel is one of debug, info, warn, error, silent. Default warn.
	LogLevel string `json:"log_level,omitempty"`
	// Outbound is a sing-box `sudoku` outbound as SUDOKU-ASCII/sudoku-sing-box
	// reads it; unknown fields (tag, detour, ...) are ignored.
	Outbound OutboundOptions `json:"outbound"`
}

type HTTPMaskOptions struct {
	Disable   bool   `json:"disable"`
	Mode      string `json:"mode,omitempty"`
	TLS       bool   `json:"tls,omitempty"`
	Host      string `json:"host,omitempty"`
	PathRoot  string `json:"path_root,omitempty"`
	Multiplex string `json:"multiplex,omitempty"`
}

type ReverseOptions struct {
	Routes []json.RawMessage `json:"routes,omitempty"`
}

// OutboundOptions mirrors option.SudokuOutboundOptions of sudoku-sing-box.
type OutboundOptions struct {
	Server             string          `json:"server"`
	ServerPort         uint16          `json:"server_port"`
	Key                string          `json:"key"`
	AEADMethod         string          `json:"aead,omitempty"`
	PaddingMin         *int            `json:"padding_min,omitempty"`
	PaddingMax         *int            `json:"padding_max,omitempty"`
	ASCII              string          `json:"ascii,omitempty"`
	CustomTable        string          `json:"custom_table,omitempty"`
	CustomTables       []string        `json:"custom_tables,omitempty"`
	EnablePureDownlink *bool           `json:"enable_pure_downlink,omitempty"`
	Multiplex          string          `json:"multiplex,omitempty"`
	DisableHTTPMask    bool            `json:"disable_http_mask,omitempty"`
	HTTPMaskMode       string          `json:"http_mask_mode,omitempty"`
	HTTPMaskMultiplex  string          `json:"http_mask_multiplex,omitempty"`
	HTTPMaskPathRoot   string          `json:"http_mask_path_root,omitempty"`
	HTTPMaskTLS        bool            `json:"http_mask_tls,omitempty"`
	HTTPMaskHost       string          `json:"http_mask_host,omitempty"`
	HTTPMaskStrategy   string          `json:"http_mask_strategy,omitempty"`
	HTTPMask           HTTPMaskOptions `json:"httpmask,omitempty"`
	Reverse            ReverseOptions  `json:"reverse,omitempty"`
}

// UnmarshalJSON keeps sudoku-sing-box semantics: a non-null `httpmask` object
// replaces the flat http_mask_* fields; otherwise a top-level `path_root` is a
// legacy spelling of http_mask_path_root.
func (o *OutboundOptions) UnmarshalJSON(data []byte) error {
	type alias OutboundOptions
	if err := json.Unmarshal(data, (*alias)(o)); err != nil {
		return err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	var mask HTTPMaskOptions
	if ok, err := unmarshalOptional(object, "httpmask", &mask); err != nil {
		return err
	} else if ok {
		o.DisableHTTPMask = mask.Disable
		o.HTTPMaskMode = mask.Mode
		o.HTTPMaskMultiplex = mask.Multiplex
		o.HTTPMaskTLS = mask.TLS
		o.HTTPMaskHost = mask.Host
		o.HTTPMaskPathRoot = mask.PathRoot
		o.HTTPMask = mask
		return nil
	}
	if strings.TrimSpace(o.HTTPMaskPathRoot) == "" {
		var pathRoot string
		if ok, err := unmarshalOptional(object, "path_root", &pathRoot); err != nil {
			return err
		} else if ok {
			o.HTTPMaskPathRoot = pathRoot
		}
	}
	return nil
}

func unmarshalOptional(object map[string]json.RawMessage, key string, out any) (bool, error) {
	raw, ok := object[key]
	if !ok {
		return false, nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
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
	// A reverse client publishes local services through the server; a SOCKS
	// hand-off has nothing to publish, so refuse instead of dropping it.
	if len(outbound.Reverse.Routes) > 0 {
		return errors.New("outbound.reverse is not supported by the plugin")
	}
	return nil
}

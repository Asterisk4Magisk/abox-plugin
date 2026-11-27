// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	core "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"
)

// buildXrayConfig creates a SOCKS inbound and a default VLESS outbound.
// In ROOT mode XDRIVE storage connections use a second outbound back to BOX.
func buildXrayConfig(config *Config) (*core.Config, error) {
	host, portText, err := net.SplitHostPort(config.Listen)
	if err != nil {
		return nil, fmt.Errorf("invalid listen address %q: %w", config.Listen, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid listen port in %q", config.Listen)
	}
	outbound, err := translateOutbound(config.Outbound, config.Dial)
	if err != nil {
		return nil, err
	}
	outbounds := []any{outbound}
	if config.DialProxy != "" {
		proxyHost, proxyPortText, err := net.SplitHostPort(config.DialProxy)
		if err != nil || !net.ParseIP(proxyHost).IsLoopback() {
			return nil, fmt.Errorf("invalid loopback dial_proxy address %q", config.DialProxy)
		}
		proxyPort, err := strconv.Atoi(proxyPortText)
		if err != nil || proxyPort < 1 || proxyPort > 65535 {
			return nil, fmt.Errorf("invalid dial_proxy port in %q", config.DialProxy)
		}
		const dialProxyTag = "storage-dial"
		stream := outbound["streamSettings"].(map[string]any)
		mergeJSON(stream, map[string]any{"sockopt": map[string]any{"dialerProxy": dialProxyTag}})
		outbounds = append(outbounds, map[string]any{
			"tag":      dialProxyTag,
			"protocol": "socks",
			"settings": map[string]any{"address": proxyHost, "port": proxyPort},
		})
	}
	level, err := xrayLogLevel(config.LogLevel)
	if err != nil {
		return nil, err
	}
	document := map[string]any{
		"log": map[string]any{"loglevel": level, "access": "none"},
		"inbounds": []any{map[string]any{
			"tag":      "socks",
			"listen":   host,
			"port":     port,
			"protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": true, "ip": host},
		}},
		"outbounds": outbounds,
	}
	content, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	decoded, err := serial.DecodeJSONConfig(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("xray config: %w", err)
	}
	built, err := decoded.Build()
	if err != nil {
		return nil, fmt.Errorf("xray config: %w", err)
	}
	return built, nil
}

// newInstance builds and starts Xray for config. The protect socket, when
// set, applies to every socket Xray dials from then on.
func newInstance(config *Config) (*core.Instance, error) {
	built, err := buildXrayConfig(config)
	if err != nil {
		return nil, err
	}
	if err = registerProtect(config.ProtectPath); err != nil {
		return nil, err
	}
	instance, err := core.New(built)
	if err != nil {
		return nil, fmt.Errorf("xray: %w", err)
	}
	if err = instance.Start(); err != nil {
		_ = instance.Close()
		return nil, fmt.Errorf("xray start: %w", err)
	}
	return instance, nil
}

func xrayLogLevel(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug", "trace":
		return "debug", nil
	case "info":
		return "info", nil
	case "", "warn", "warning":
		return "warning", nil
	case "error":
		return "error", nil
	case "silent", "none", "off":
		return "none", nil
	default:
		return "", fmt.Errorf("invalid log_level %q", value)
	}
}

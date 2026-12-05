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

// buildXrayConfig routes each SOCKS listener to its own VLESS outbound.
func buildXrayConfig(configs ...*Config) (*core.Config, error) {
	level, err := xrayLogLevel(configs[0].LogLevel)
	if err != nil {
		return nil, err
	}
	inbounds := make([]any, 0, len(configs))
	outbounds := make([]any, 0, len(configs))
	rules := make([]any, 0, len(configs))
	for index, config := range configs {
		host, portText, err := net.SplitHostPort(config.Listen)
		if err != nil {
			return nil, fmt.Errorf("node %d: invalid listen address %q: %w", index+1, config.Listen, err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("node %d: invalid listen port in %q", index+1, config.Listen)
		}
		outbound, err := translateOutbound(config.Outbound, config.Dial)
		if err != nil {
			return nil, fmt.Errorf("node %d: %w", index+1, err)
		}
		suffix := strconv.Itoa(index + 1)
		inboundTag := "socks-" + suffix
		proxyTag := outboundTag + "-" + suffix
		outbound["tag"] = proxyTag
		inbounds = append(inbounds, map[string]any{
			"tag":      inboundTag,
			"listen":   host,
			"port":     port,
			"protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": true, "ip": host},
		})
		outbounds = append(outbounds, outbound)
		rules = append(rules, map[string]any{
			"type": "field", "inboundTag": []string{inboundTag}, "outboundTag": proxyTag,
		})
		if config.DialProxy != "" {
			// XDRIVE storage connections go back to BOX through this node's SOCKS mapping.
			storage, err := storageDialOutbound(outbound, config.DialProxy, "storage-dial-"+suffix)
			if err != nil {
				return nil, fmt.Errorf("node %d: %w", index+1, err)
			}
			outbounds = append(outbounds, storage)
		}
	}
	document := map[string]any{
		"log":       map[string]any{"loglevel": level, "access": "none"},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   map[string]any{"rules": rules},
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

func storageDialOutbound(outbound map[string]any, address, tag string) (map[string]any, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return nil, fmt.Errorf("invalid loopback dial_proxy address %q", address)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid dial_proxy port in %q", address)
	}
	stream := outbound["streamSettings"].(map[string]any)
	mergeJSON(stream, map[string]any{"sockopt": map[string]any{"dialerProxy": tag}})
	return map[string]any{
		"tag":      tag,
		"protocol": "socks",
		"settings": map[string]any{"address": host, "port": port},
	}, nil
}

func newInstance(configs ...*Config) (*core.Instance, error) {
	built, err := buildXrayConfig(configs...)
	if err != nil {
		return nil, err
	}
	var protectPath string
	var mappedAddresses []string
	for _, config := range configs {
		if config.ProtectPath == "" {
			mappedAddresses = append(mappedAddresses, config.Dial, config.DialProxy)
			continue
		}
		if protectPath != "" && protectPath != config.ProtectPath {
			return nil, fmt.Errorf("VLESS nodes must use the same protect socket")
		}
		protectPath = config.ProtectPath
	}
	if err = registerProtect(protectPath, mappedAddresses...); err != nil {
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

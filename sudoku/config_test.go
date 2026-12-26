// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"strings"
	"testing"

	sudokut "github.com/metacubex/mihomo/transport/sudoku"
)

func testKey(t *testing.T) string {
	t.Helper()
	privateKey, _, err := sudokut.GenKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return privateKey
}

func TestHTTPMaskObject(t *testing.T) {
	config, err := parseConfig([]byte(`{"listen":"127.0.0.1:1080","outbound":{
		"server":"example.com","server_port":443,"key":"k",
		"http_mask_mode":"legacy","http_mask_host":"flat.example","disable_http_mask":true,
		"httpmask":{"mode":"ws","tls":true,"host":"cdn.example","path_root":"abc","multiplex":"auto"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	mask := config.Outbound.HTTPMask
	if mask.Disable || mask.Mode != "ws" || !mask.TLS || mask.Host != "cdn.example" || mask.PathRoot != "abc" || config.Outbound.Multiplex != "" {
		t.Fatalf("httpmask object not applied: %+v", mask)
	}
}

func TestIgnoresLegacyPathRoot(t *testing.T) {
	config, err := parseConfig([]byte(`{"listen":"127.0.0.1:1080","outbound":{
		"server":"example.com","server_port":443,"key":"k","path_root":"legacy"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Outbound.HTTPMask.PathRoot != "" {
		t.Fatalf("path_root = %q", config.Outbound.HTTPMask.PathRoot)
	}
}

func TestConfigRejects(t *testing.T) {
	cases := map[string]string{
		"listen":   `{"listen":"bad","outbound":{"server":"a","server_port":1,"key":"k"}}`,
		"server":   `{"listen":"127.0.0.1:1","outbound":{"server_port":1,"key":"k"}}`,
		"port":     `{"listen":"127.0.0.1:1","outbound":{"server":"a","key":"k"}}`,
		"key":      `{"listen":"127.0.0.1:1","outbound":{"server":"a","server_port":1}}`,
		"dial":     `{"listen":"127.0.0.1:1","dial":"nope","outbound":{"server":"a","server_port":1,"key":"k"}}`,
		"log":      `{"listen":"127.0.0.1:1","log_level":"loud","outbound":{"server":"a","server_port":1,"key":"k"}}`,
		"reverse":  `{"listen":"127.0.0.1:1","outbound":{"server":"a","server_port":1,"key":"k","reverse":{"routes":[{"path":"/x","target":"127.0.0.1:80"}]}}}`,
		"json":     `{"listen":`,
		"portSize": `{"listen":"127.0.0.1:1","outbound":{"server":"a","server_port":70000,"key":"k"}}`,
	}
	for name, raw := range cases {
		if _, err := parseConfig([]byte(raw)); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

func TestProtocolDefaultsMatchMihomo(t *testing.T) {
	options := OutboundOptions{Server: "2001:db8::1", ServerPort: 8443, Key: testKey(t)}
	config, err := buildProtocolConfig(&options)
	if err != nil {
		t.Fatal(err)
	}
	defaults := sudokut.DefaultConfig()
	if config.ServerAddress != "[2001:db8::1]:8443" {
		t.Errorf("server address = %q", config.ServerAddress)
	}
	if config.AEADMethod != defaults.AEADMethod || config.PaddingRate != defaults.PaddingRate || config.EnablePureDownlink != defaults.EnablePureDownlink ||
		config.HTTPMaskMode != defaults.HTTPMaskMode || config.Multiplex != "off" {
		t.Errorf("defaults differ: %+v", config)
	}
	if config.Table == nil {
		t.Error("no table")
	}
}

func TestProtocolOptions(t *testing.T) {
	pureDownlink := false
	options := OutboundOptions{
		Server: "example.com", ServerPort: 443, Key: testKey(t),
		AEADMethod: "aes-128-gcm", PaddingRate: 0.04, EnablePureDownlink: &pureDownlink,
		Multiplex: "on", HTTPMask: HTTPMaskOptions{Mode: "ws"},
		CustomTables: []string{"xpxvvpvv", "vxpvxvvp"}, ASCII: "prefer_entropy",
	}
	config, err := buildProtocolConfig(&options)
	if err != nil {
		t.Fatal(err)
	}
	if config.AEADMethod != "aes-128-gcm" || config.PaddingRate != 0.04 || config.EnablePureDownlink {
		t.Errorf("options not applied: %+v", config)
	}
	if config.Multiplex != "on" || !config.SessionMuxEnabled() {
		t.Errorf("multiplex = %q", config.Multiplex)
	}
	if config.HTTPMaskMode != "ws" {
		t.Errorf("http mask mode not applied: %q", config.HTTPMaskMode)
	}
	if len(config.Tables) != 2 {
		t.Errorf("custom tables = %d", len(config.Tables))
	}
}

func TestProtocolValidation(t *testing.T) {
	options := OutboundOptions{Server: "a", ServerPort: 1, Key: testKey(t), PaddingRate: 1.01}
	if _, err := buildProtocolConfig(&options); err == nil || !strings.Contains(err.Error(), "padding") {
		t.Fatalf("padding error = %v", err)
	}
	options = OutboundOptions{Server: "a", ServerPort: 1, Key: testKey(t), AEADMethod: "rot13"}
	if _, err := buildProtocolConfig(&options); err == nil {
		t.Fatal("invalid aead accepted")
	}
}

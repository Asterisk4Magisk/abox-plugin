// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vless.json")
	if err := os.WriteFile(path, []byte(`{"proxies":[`+content+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const validConfig = `{
  "listen": "127.0.0.1:40001",
  "dial": "127.0.0.1:40002",
  "protect_path": "/tmp/protect.sock",
  "log_level": "warn",
  "outbound": {
    "type": "vless",
    "tag": "proxy",
    "server": "example.com",
    "server_port": 443,
    "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811",
    "flow": "xtls-rprx-vision",
    "encryption": "none",
    "tls": {
      "enabled": true,
      "server_name": "www.example.com",
      "utls": {"enabled": true, "fingerprint": "chrome"},
      "reality": {
        "enabled": true,
        "public_key": "pbk",
        "short_id": "0123",
        "spider_x": "/x",
        "mldsa65_verify": "pqv"
      }
    },
    "transport": {
      "type": "xhttp",
      "path": "/split",
      "host": "cdn.example.com",
      "mode": "packet-up",
      "extra": {"xPaddingBytes": "100-1000"}
    }
  }
}`

func TestLoadConfigValid(t *testing.T) {
	configs, err := loadConfigs(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	config := configs[0]
	if config.Listen != "127.0.0.1:40001" || config.Dial != "127.0.0.1:40002" || config.ProtectPath != "/tmp/protect.sock" {
		t.Fatalf("envelope = %+v", config)
	}
	outbound := config.Outbound
	if outbound.Server != "example.com" || outbound.ServerPort != 443 || outbound.Flow != "xtls-rprx-vision" {
		t.Fatalf("outbound = %+v", outbound)
	}
	if outbound.TLS == nil || outbound.TLS.Reality == nil || outbound.TLS.Reality.SpiderX != "/x" || outbound.TLS.Reality.MLDSA65Verify != "pqv" {
		t.Fatalf("reality = %+v", outbound.TLS)
	}
	if outbound.Transport == nil || outbound.Transport.Type != "xhttp" || outbound.Transport.Mode != "packet-up" {
		t.Fatalf("transport = %+v", outbound.Transport)
	}
	var extra map[string]any
	if err = json.Unmarshal(outbound.Transport.Extra, &extra); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(extra, map[string]any{"xPaddingBytes": "100-1000"}) {
		t.Fatalf("extra = %v", extra)
	}
	if !reflect.DeepEqual([]string(outbound.Transport.Host), []string{"cdn.example.com"}) {
		t.Fatalf("host = %v", outbound.Transport.Host)
	}
}

func TestLoadConfigListable(t *testing.T) {
	for _, alpn := range []string{`"h2"`, `["h2","http/1.1"]`} {
		content := strings.Replace(validConfig, `"server_name": "www.example.com",`, `"server_name": "www.example.com", "alpn": `+alpn+`,`, 1)
		configs, err := loadConfigs(writeConfig(t, content))
		if err != nil {
			t.Fatalf("alpn %s: %v", alpn, err)
		}
		config := configs[0]
		if len(config.Outbound.TLS.ALPN) == 0 || config.Outbound.TLS.ALPN[0] != "h2" {
			t.Fatalf("alpn %s parsed as %v", alpn, config.Outbound.TLS.ALPN)
		}
	}
}

func TestLoadConfigRejects(t *testing.T) {
	cases := []struct {
		name, old, new, field string
	}{
		{"multiplex", `"flow": "xtls-rprx-vision",`, `"flow": "xtls-rprx-vision", "multiplex": {"enabled": true},`, "multiplex"},
		{"stream settings array", `"flow": "xtls-rprx-vision",`, `"flow": "xtls-rprx-vision", "xray_stream_settings": [],`, "xray_stream_settings"},
		{"finalmask string", `"flow": "xtls-rprx-vision",`, `"flow": "xtls-rprx-vision", "xray_finalmask": "x",`, "xray_finalmask"},
		{"extra number", `"extra": {"xPaddingBytes": "100-1000"}`, `"extra": 1`, "extra"},
		{"missing uuid", `"uuid": "b831381d-6324-4d53-ad4f-8cda48b30811",`, ``, "uuid"},
		{"wrong type", `"type": "vless",`, `"type": "vmess",`, "type"},
		{"missing listen", `"listen": "127.0.0.1:40001",`, ``, "listen"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			content := strings.Replace(validConfig, test.old, test.new, 1)
			if content == validConfig {
				t.Fatal("test case did not change the config")
			}
			_, err := loadConfigs(writeConfig(t, content))
			if err == nil || !strings.Contains(err.Error(), test.field) {
				t.Fatalf("error = %v, want mention of %q", err, test.field)
			}
		})
	}
}

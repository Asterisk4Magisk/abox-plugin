// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Config describes one VLESS outbound in the configuration file.
type Config struct {
	// Listen is the loopback SOCKS5 address the core forwards the outbound to.
	Listen string `json:"listen"`
	// Dial, when set, replaces the server address for every connection: the
	// core's loopback mapping inbound (ROOT mode, no protect socket).
	Dial string `json:"dial,omitempty"`
	// DialProxy is the core's loopback SOCKS5 inbound for XDRIVE storage connections.
	DialProxy string `json:"dial_proxy,omitempty"`
	// ProtectPath is the core's protect socket (VPN mode).
	ProtectPath string `json:"protect_path,omitempty"`
	LogLevel    string `json:"log_level,omitempty"`
	// Outbound is the node as AsteriskBOX stores it: a sing-box vless
	// outbound plus the Xray extension fields.
	Outbound Outbound `json:"outbound"`
}

type Outbound struct {
	Type           string            `json:"type"`
	Tag            string            `json:"tag,omitempty"`
	Server         string            `json:"server"`
	ServerPort     uint16            `json:"server_port"`
	UUID           string            `json:"uuid"`
	Flow           string            `json:"flow,omitempty"`
	Encryption     string            `json:"encryption,omitempty"`
	PacketEncoding string            `json:"packet_encoding,omitempty"`
	TLS            *TLSOptions       `json:"tls,omitempty"`
	Transport      *TransportOptions `json:"transport,omitempty"`
	Multiplex      *MultiplexOptions `json:"multiplex,omitempty"`
	// XrayFinalmask is streamSettings.finalmask (link parameter fm).
	XrayFinalmask json.RawMessage `json:"xray_finalmask,omitempty"`
	// XrayStreamSettings is deep-merged into the generated streamSettings last.
	XrayStreamSettings json.RawMessage `json:"xray_stream_settings,omitempty"`
}

type TLSOptions struct {
	Enabled               bool            `json:"enabled"`
	ServerName            string          `json:"server_name,omitempty"`
	Insecure              bool            `json:"insecure,omitempty"`
	ALPN                  Listable        `json:"alpn,omitempty"`
	CertificateServerName string          `json:"certificate_server_name,omitempty"`
	PinnedPeerCertSHA256  string          `json:"pinned_peer_cert_sha256,omitempty"`
	UTLS                  *UTLSOptions    `json:"utls,omitempty"`
	ECH                   *ECHOptions     `json:"ech,omitempty"`
	Reality               *RealityOptions `json:"reality,omitempty"`
}

type UTLSOptions struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type ECHOptions struct {
	Enabled bool     `json:"enabled"`
	Config  Listable `json:"config,omitempty"`
}

type RealityOptions struct {
	Enabled       bool   `json:"enabled"`
	PublicKey     string `json:"public_key,omitempty"`
	ShortID       string `json:"short_id,omitempty"`
	SpiderX       string `json:"spider_x,omitempty"`
	MLDSA65Verify string `json:"mldsa65_verify,omitempty"`
}

type TransportOptions struct {
	Type                string              `json:"type"`
	Path                string              `json:"path,omitempty"`
	Host                Listable            `json:"host,omitempty"`
	Headers             map[string]Listable `json:"headers,omitempty"`
	ServiceName         string              `json:"service_name,omitempty"`
	Authority           string              `json:"authority,omitempty"`
	MultiMode           bool                `json:"multi_mode,omitempty"`
	Mode                string              `json:"mode,omitempty"`
	Extra               json.RawMessage     `json:"extra,omitempty"`
	MaxEarlyData        uint32              `json:"max_early_data,omitempty"`
	EarlyDataHeaderName string              `json:"early_data_header_name,omitempty"`
	HeaderType          string              `json:"header_type,omitempty"`
	MTU                 int                 `json:"mtu,omitempty"`
	TTI                 int                 `json:"tti,omitempty"`
	Seed                string              `json:"seed,omitempty"`
	Service             string              `json:"service,omitempty"`
	RemoteFolder        string              `json:"remote_folder,omitempty"`
	Secrets             Listable            `json:"secrets,omitempty"`
}

type MultiplexOptions struct {
	Enabled bool `json:"enabled"`
}

// Listable accepts a JSON string or an array of strings, like sing-box.
type Listable []string

func (l *Listable) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*l = Listable{single}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return errors.New("expected a string or an array of strings")
	}
	*l = many
	return nil
}

func loadConfigs(path string) ([]*Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var document struct {
		Proxies []*Config `json:"proxies"`
	}
	if err = json.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if len(document.Proxies) == 0 {
		return nil, errors.New("config: proxies must contain at least one entry")
	}
	for index, node := range document.Proxies {
		if node == nil {
			return nil, fmt.Errorf("node %d: config is required", index+1)
		}
		if err = node.validate(); err != nil {
			return nil, fmt.Errorf("node %d: %w", index+1, err)
		}
	}
	return document.Proxies, nil
}

func (c *Config) validate() error {
	if c.Listen == "" {
		return errors.New("config: listen is required")
	}
	o := &c.Outbound
	switch {
	case o.Type != "vless":
		return fmt.Errorf("config: outbound type %q is not vless", o.Type)
	case o.Server == "":
		return errors.New("config: outbound server is required")
	case o.ServerPort == 0:
		return errors.New("config: outbound server_port is required")
	case o.UUID == "":
		return errors.New("config: outbound uuid is required")
	case o.Multiplex != nil && o.Multiplex.Enabled:
		return errors.New("config: sing-box multiplex is not supported by Xray; disable multiplex for this outbound")
	}
	if err := requireObject("xray_finalmask", o.XrayFinalmask); err != nil {
		return err
	}
	if err := requireObject("xray_stream_settings", o.XrayStreamSettings); err != nil {
		return err
	}
	if o.Transport != nil {
		if err := requireObject("transport.extra", o.Transport.Extra); err != nil {
			return err
		}
	}
	return nil
}

// requireObject accepts an absent or null field, or a JSON object.
func requireObject(field string, raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] != '{' {
		return fmt.Errorf("config: %s must be a JSON object", field)
	}
	return nil
}

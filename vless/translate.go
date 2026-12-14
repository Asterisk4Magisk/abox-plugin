// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// outboundTag identifies the default outbound in the generated Xray config.
const outboundTag = "proxy"

const webSocketEarlyDataHeader = "Sec-WebSocket-Protocol"

// translateOutbound turns the stored node into an Xray vless outbound object.
// The mapping follows AsteriskNG (features/proxy/server/model/XrayOutbound.kt).
// dial, when set, replaces the server address (ROOT mode loopback mapping).
func translateOutbound(o Outbound, dial string) (map[string]any, error) {
	address, port := o.Server, int(o.ServerPort)
	if dial != "" {
		host, portText, err := net.SplitHostPort(dial)
		if err != nil {
			return nil, fmt.Errorf("invalid dial address %q: %w", dial, err)
		}
		if port, err = strconv.Atoi(portText); err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("invalid dial port in %q", dial)
		}
		address = host
	}
	settings := map[string]any{
		"address":    address,
		"port":       port,
		"id":         o.UUID,
		"encryption": firstNonEmpty(o.Encryption, "none"),
	}
	putNonEmpty(settings, "flow", o.Flow)

	stream, err := streamSettings(o)
	if err != nil {
		return nil, err
	}
	if dial != "" && net.ParseIP(strings.Trim(o.Server, "[]")) == nil {
		fillServerNames(stream, o.Server)
	}
	if len(o.XrayStreamSettings) > 0 && string(o.XrayStreamSettings) != "null" {
		var override map[string]any
		if err = json.Unmarshal(o.XrayStreamSettings, &override); err != nil {
			return nil, fmt.Errorf("xray_stream_settings: %w", err)
		}
		// A legacy override can still select the transport via "network".
		if network, ok := override["network"]; ok {
			if _, hasMethod := override["method"]; !hasMethod {
				override["method"] = network
			}
			delete(override, "network")
		}
		mergeJSON(stream, override)
	}
	outbound := map[string]any{
		"tag":            outboundTag,
		"protocol":       "vless",
		"settings":       settings,
		"streamSettings": stream,
	}
	network, _ := stream["method"].(string)
	if strings.EqualFold(network, "xdrive") {
		delete(settings, "flow")
		outbound["mux"] = map[string]any{"enabled": true, "xudpProxyUDP443": "reject"}
	}
	return outbound, nil
}

func streamSettings(o Outbound) (map[string]any, error) {
	transport := o.Transport
	if transport == nil {
		transport = &TransportOptions{}
	}
	stream := map[string]any{}
	switch transport.Type {
	case "", "raw", "tcp":
		stream["method"] = "raw"
		putRawSettings(stream, transport)
	case "ws":
		stream["method"] = "websocket"
		settings, err := webSocketSettings(transport)
		if err != nil {
			return nil, err
		}
		stream["wsSettings"] = settings
	case "grpc":
		stream["method"] = "grpc"
		settings := map[string]any{}
		putNonEmpty(settings, "serviceName", transport.ServiceName)
		putNonEmpty(settings, "authority", transport.Authority)
		if transport.MultiMode {
			settings["multiMode"] = true
		}
		stream["grpcSettings"] = settings
	case "httpupgrade":
		stream["method"] = "httpupgrade"
		settings := map[string]any{}
		putNonEmpty(settings, "path", transport.Path)
		putHostAndHeaders(settings, transport)
		stream["httpupgradeSettings"] = settings
	case "xhttp":
		stream["method"] = "xhttp"
		settings := map[string]any{}
		putNonEmpty(settings, "path", transport.Path)
		putNonEmpty(settings, "host", firstValue(transport.Host))
		putNonEmpty(settings, "mode", transport.Mode)
		if extra, err := jsonObject(transport.Extra); err != nil {
			return nil, fmt.Errorf("transport.extra: %w", err)
		} else if extra != nil {
			settings["extra"] = extra
		}
		stream["xhttpSettings"] = settings
	case "xdrive":
		stream["method"] = "xdrive"
		settings := map[string]any{"service": "google-drive"}
		extra, err := jsonObject(transport.Extra)
		if err != nil {
			return nil, fmt.Errorf("transport.extra: %w", err)
		}
		mergeJSON(settings, extra)
		putNonEmpty(settings, "service", transport.Service)
		putNonEmpty(settings, "remoteFolder", transport.RemoteFolder)
		if len(transport.Secrets) > 0 {
			settings["secrets"] = transport.Secrets
		}
		stream["xdriveSettings"] = settings
	case "mkcp":
		stream["method"] = "mkcp"
		settings := map[string]any{}
		if transport.MTU > 0 {
			settings["mtu"] = transport.MTU
		}
		if transport.TTI > 0 {
			settings["tti"] = transport.TTI
		}
		stream["kcpSettings"] = settings
		if (transport.HeaderType != "" && !strings.EqualFold(transport.HeaderType, "none")) || transport.Seed != "" {
			stream["finalmask"] = map[string]any{"udp": kcpFinalMask(transport)}
		}
	case "http", "quic":
		return nil, fmt.Errorf("Xray does not support the %s transport; use XHTTP instead", transport.Type)
	default:
		return nil, fmt.Errorf("unsupported transport type %q", transport.Type)
	}

	if err := putSecurity(stream, o.TLS); err != nil {
		return nil, err
	}
	finalmask, err := jsonObject(o.XrayFinalmask)
	if err != nil {
		return nil, fmt.Errorf("xray_finalmask: %w", err)
	}
	if finalmask != nil {
		existing, _ := stream["finalmask"].(map[string]any)
		if existing == nil {
			existing = map[string]any{}
		}
		mergeJSON(existing, finalmask)
		stream["finalmask"] = existing
	}
	return stream, nil
}

func putSecurity(stream map[string]any, options *TLSOptions) error {
	if options == nil || !options.Enabled {
		return nil
	}
	if options.Insecure {
		return fmt.Errorf("Xray removed allowInsecure; pin the certificate with pinned_peer_cert_sha256 (pcs) or certificate_server_name (vcn) instead of insecure")
	}
	fingerprint := ""
	if options.UTLS != nil {
		fingerprint = options.UTLS.Fingerprint
	}
	if options.Reality != nil && options.Reality.Enabled {
		reality := map[string]any{}
		putNonEmpty(reality, "serverName", options.ServerName)
		reality["fingerprint"] = firstNonEmpty(fingerprint, "chrome")
		putNonEmpty(reality, "password", options.Reality.PublicKey)
		putNonEmpty(reality, "shortId", options.Reality.ShortID)
		putNonEmpty(reality, "mldsa65Verify", options.Reality.MLDSA65Verify)
		putNonEmpty(reality, "spiderX", options.Reality.SpiderX)
		stream["security"] = "reality"
		stream["realitySettings"] = reality
		return nil
	}
	settings := map[string]any{}
	putNonEmpty(settings, "serverName", options.ServerName)
	putNonEmpty(settings, "fingerprint", fingerprint)
	if alpn := csvValues(strings.Join(options.ALPN, ",")); len(alpn) > 0 {
		settings["alpn"] = alpn
	}
	if options.ECH != nil && options.ECH.Enabled {
		putNonEmpty(settings, "echConfigList", firstValue(options.ECH.Config))
	}
	putNonEmpty(settings, "pinnedPeerCertSha256", options.PinnedPeerCertSHA256)
	putNonEmpty(settings, "verifyPeerCertByName", options.CertificateServerName)
	stream["security"] = "tls"
	stream["tlsSettings"] = settings
	return nil
}

// putRawSettings writes the raw (TCP) header obfuscation, as NG's putRawSettings.
func putRawSettings(stream map[string]any, transport *TransportOptions) {
	headerType := strings.TrimSpace(transport.HeaderType)
	if headerType == "" || headerType == "none" {
		return
	}
	header := map[string]any{"type": headerType}
	if headerType == "http" {
		request := map[string]any{}
		if paths := csvValues(transport.Path); len(paths) > 0 {
			request["path"] = paths
		}
		if hosts := csvValues(strings.Join(transport.Host, ",")); len(hosts) > 0 {
			request["headers"] = map[string]any{"Host": hosts}
		}
		header["request"] = request
	}
	stream["rawSettings"] = map[string]any{"header": header}
}

func webSocketSettings(transport *TransportOptions) (map[string]any, error) {
	settings := map[string]any{}
	path := transport.Path
	if transport.MaxEarlyData > 0 {
		name := transport.EarlyDataHeaderName
		if name != "" && !strings.EqualFold(name, webSocketEarlyDataHeader) {
			return nil, fmt.Errorf("Xray WebSocket early data only uses %s, not %q", webSocketEarlyDataHeader, name)
		}
		if path == "" {
			path = "/"
		}
		separator := "?"
		if strings.Contains(path, "?") {
			separator = "&"
		}
		path += separator + "ed=" + strconv.FormatUint(uint64(transport.MaxEarlyData), 10)
	}
	putNonEmpty(settings, "path", path)
	putHostAndHeaders(settings, transport)
	return settings, nil
}

// putHostAndHeaders splits the Host header out of headers, as NG's
// httpTransportHeaders: an explicit host wins, then the Host header.
func putHostAndHeaders(settings map[string]any, transport *TransportOptions) {
	host := firstValue(transport.Host)
	headers := map[string]any{}
	for name, values := range transport.Headers {
		if strings.EqualFold(name, "Host") {
			if host == "" {
				host = firstValue(values)
			}
			continue
		}
		if value := firstValue(values); value != "" {
			headers[name] = value
		}
	}
	putNonEmpty(settings, "host", host)
	if len(headers) > 0 {
		settings["headers"] = headers
	}
}

// Legacy clients send separate fields. FinalMask applies the security layer
// first, then the outer packet header.
func kcpFinalMask(transport *TransportOptions) []any {
	masks := []any{kcpLegacyMask("", transport.Seed)}
	headerType := strings.ToLower(strings.TrimSpace(transport.HeaderType))
	if headerType != "" && headerType != "none" {
		value := ""
		if headerType == "dns" {
			value = firstValue(transport.Host)
		}
		if headerType == "wechat-video" {
			headerType = "wechat"
		}
		masks = append(masks, kcpLegacyMask(headerType, value))
	}
	return masks
}

func kcpLegacyMask(header, value string) map[string]any {
	mask := map[string]any{"type": "mkcp-legacy"}
	if header != "" || value != "" {
		settings := map[string]any{}
		putNonEmpty(settings, "header", header)
		putNonEmpty(settings, "value", value)
		mask["settings"] = settings
	}
	return mask
}

// fillServerNames keeps SNI and Host on the real server name when the
// connection goes to the loopback mapping address instead.
func fillServerNames(stream map[string]any, server string) {
	for _, key := range []string{"tlsSettings", "realitySettings"} {
		if settings, ok := stream[key].(map[string]any); ok && settings["serverName"] == nil {
			settings["serverName"] = server
		}
	}
	for _, key := range []string{"wsSettings", "httpupgradeSettings", "xhttpSettings"} {
		if settings, ok := stream[key].(map[string]any); ok && settings["host"] == nil {
			settings["host"] = server
		}
	}
}

// mergeJSON deep-merges src into dst: objects merge recursively, arrays and
// scalars replace.
func mergeJSON(dst, src map[string]any) {
	for key, value := range src {
		if nested, ok := value.(map[string]any); ok {
			if existing, ok := dst[key].(map[string]any); ok {
				mergeJSON(existing, nested)
				continue
			}
		}
		dst[key] = value
	}
}

func jsonObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("must be a JSON object: %w", err)
	}
	return object, nil
}

func csvValues(value string) []string {
	var values []string
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			values = append(values, part)
		}
	}
	return values
}

func firstValue(values []string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func putNonEmpty(target map[string]any, key, value string) {
	if value != "" {
		target[key] = value
	}
}

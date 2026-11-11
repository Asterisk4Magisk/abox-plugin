// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const testUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

// outboundJSON is a vless outbound with the given extra top-level members.
func outboundJSON(members string) string {
	base := `"type":"vless","tag":"proxy","server":"example.com","server_port":443,"uuid":"` + testUUID + `"`
	if members == "" {
		return "{" + base + "}"
	}
	return "{" + base + "," + members + "}"
}

func translateJSON(t *testing.T, outbound, dial string) (map[string]any, error) {
	t.Helper()
	var parsed Outbound
	if err := json.Unmarshal([]byte(outbound), &parsed); err != nil {
		t.Fatalf("outbound fixture: %v", err)
	}
	return translateOutbound(parsed, dial)
}

// normalized round-trips through JSON so numbers and maps compare by value.
func normalized(t *testing.T, value any) any {
	t.Helper()
	content, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err = json.Unmarshal(content, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestTranslate(t *testing.T) {
	cases := []struct {
		name     string
		members  string
		settings string // expected settings; empty means the plain defaults
		stream   string // expected streamSettings
	}{
		{
			name:   "raw",
			stream: `{"network":"raw"}`,
		},
		{
			name:    "raw http header",
			members: `"transport":{"type":"raw","header_type":"http","host":"x.com,y.com","path":"/a,/b"}`,
			stream:  `{"network":"raw","rawSettings":{"header":{"type":"http","request":{"path":["/a","/b"],"headers":{"Host":["x.com","y.com"]}}}}}`,
		},
		{
			name: "ws tls",
			members: `"tls":{"enabled":true,"server_name":"sni.com","alpn":["h2","http/1.1"],"utls":{"enabled":true,"fingerprint":"chrome"},` +
				`"ech":{"enabled":true,"config":["AEX+DQ"]},"certificate_server_name":"vcn.com","pinned_peer_cert_sha256":"abcd"},` +
				`"transport":{"type":"ws","path":"/ws","headers":{"Host":"h.com","X-A":"1"},"max_early_data":2048,"early_data_header_name":"Sec-WebSocket-Protocol"}`,
			stream: `{"network":"websocket","security":"tls",` +
				`"tlsSettings":{"serverName":"sni.com","fingerprint":"chrome","alpn":["h2","http/1.1"],"echConfigList":"AEX+DQ","pinnedPeerCertSha256":"abcd","verifyPeerCertByName":"vcn.com"},` +
				`"wsSettings":{"path":"/ws?ed=2048","host":"h.com","headers":{"X-A":"1"}}}`,
		},
		{
			name:    "grpc multi",
			members: `"transport":{"type":"grpc","service_name":"svc","authority":"a.com","multi_mode":true}`,
			stream:  `{"network":"grpc","grpcSettings":{"serviceName":"svc","authority":"a.com","multiMode":true}}`,
		},
		{
			name:    "httpupgrade",
			members: `"transport":{"type":"httpupgrade","path":"/up","host":"h.com","headers":{"X-B":"2"}}`,
			stream:  `{"network":"httpupgrade","httpupgradeSettings":{"path":"/up","host":"h.com","headers":{"X-B":"2"}}}`,
		},
		{
			name:    "xhttp",
			members: `"transport":{"type":"xhttp","path":"/split","host":"cdn.com","mode":"stream-one","extra":{"xPaddingBytes":"100-1000"}}`,
			stream:  `{"network":"xhttp","xhttpSettings":{"path":"/split","host":"cdn.com","mode":"stream-one","extra":{"xPaddingBytes":"100-1000"}}}`,
		},
		{
			name:    "mkcp",
			members: `"transport":{"type":"mkcp","header_type":"wechat-video","seed":"s","mtu":1350,"tti":20}`,
			stream: `{"network":"mkcp","kcpSettings":{"mtu":1350,"tti":20},"finalmask":{"udp":[` +
				`{"type":"mkcp-legacy","settings":{"header":"wechat"}},{"type":"mkcp-legacy","settings":{"value":"s"}}]}}`,
		},
		{
			name:    "mkcp dns header",
			members: `"transport":{"type":"mkcp","header_type":"dns","host":"q.example"}`,
			stream: `{"network":"mkcp","kcpSettings":{},"finalmask":{"udp":[` +
				`{"type":"mkcp-legacy","settings":{"header":"dns","value":"q.example"}},{"type":"mkcp-legacy"}]}}`,
		},
		{
			name: "reality vision",
			members: `"flow":"xtls-rprx-vision","tls":{"enabled":true,"server_name":"www.apple.com",` +
				`"reality":{"enabled":true,"public_key":"pbk","short_id":"0123","spider_x":"/x","mldsa65_verify":"pqv"}}`,
			settings: `{"address":"example.com","port":443,"id":"` + testUUID + `","encryption":"none","flow":"xtls-rprx-vision"}`,
			stream: `{"network":"raw","security":"reality","realitySettings":{"serverName":"www.apple.com","fingerprint":"chrome",` +
				`"password":"pbk","shortId":"0123","mldsa65Verify":"pqv","spiderX":"/x"}}`,
		},
		{
			name:     "vless encryption",
			members:  `"encryption":"mlkem768x25519plus.native.0rtt.abc"`,
			settings: `{"address":"example.com","port":443,"id":"` + testUUID + `","encryption":"mlkem768x25519plus.native.0rtt.abc"}`,
			stream:   `{"network":"raw"}`,
		},
		{
			name:    "finalmask merges into mkcp",
			members: `"transport":{"type":"mkcp"},"xray_finalmask":{"tcp":[{"type":"fragment"}]}`,
			stream:  `{"network":"mkcp","kcpSettings":{},"finalmask":{"udp":[{"type":"mkcp-legacy"}],"tcp":[{"type":"fragment"}]}}`,
		},
		{
			name: "stream settings override",
			members: `"transport":{"type":"ws","path":"/ws"},` +
				`"xray_stream_settings":{"sockopt":{"tcpFastOpen":true},"wsSettings":{"heartbeatPeriod":30,"path":"/over"}}`,
			stream: `{"network":"websocket","wsSettings":{"path":"/over","heartbeatPeriod":30},"sockopt":{"tcpFastOpen":true}}`,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result, err := translateJSON(t, outboundJSON(test.members), "")
			if err != nil {
				t.Fatal(err)
			}
			settings := test.settings
			if settings == "" {
				settings = `{"address":"example.com","port":443,"id":"` + testUUID + `","encryption":"none"}`
			}
			want := `{"tag":"proxy","protocol":"vless","settings":` + settings + `,"streamSettings":` + test.stream + `}`
			var expected any
			if err = json.Unmarshal([]byte(want), &expected); err != nil {
				t.Fatalf("expected fixture: %v", err)
			}
			if got := normalized(t, result); !reflect.DeepEqual(got, expected) {
				gotJSON, _ := json.Marshal(got)
				t.Fatalf("got  %s\nwant %s", gotJSON, want)
			}
		})
	}
}

func TestTranslateDialMapping(t *testing.T) {
	stream := func(t *testing.T, result map[string]any) map[string]any {
		t.Helper()
		return normalized(t, result["streamSettings"]).(map[string]any)
	}
	t.Run("domain server fills names", func(t *testing.T) {
		result, err := translateJSON(t, outboundJSON(`"tls":{"enabled":true},"transport":{"type":"ws","path":"/ws"}`), "127.0.0.1:5000")
		if err != nil {
			t.Fatal(err)
		}
		settings := normalized(t, result["settings"]).(map[string]any)
		if settings["address"] != "127.0.0.1" || settings["port"] != float64(5000) {
			t.Fatalf("settings = %v", settings)
		}
		s := stream(t, result)
		if s["tlsSettings"].(map[string]any)["serverName"] != "example.com" {
			t.Fatalf("tlsSettings = %v", s["tlsSettings"])
		}
		if s["wsSettings"].(map[string]any)["host"] != "example.com" {
			t.Fatalf("wsSettings = %v", s["wsSettings"])
		}
	})
	t.Run("reality and xhttp", func(t *testing.T) {
		result, err := translateJSON(t, outboundJSON(`"tls":{"enabled":true,"reality":{"enabled":true,"public_key":"k"}},"transport":{"type":"xhttp"}`), "127.0.0.1:5000")
		if err != nil {
			t.Fatal(err)
		}
		s := stream(t, result)
		if s["realitySettings"].(map[string]any)["serverName"] != "example.com" || s["xhttpSettings"].(map[string]any)["host"] != "example.com" {
			t.Fatalf("stream = %v", s)
		}
	})
	t.Run("ip server leaves names unset", func(t *testing.T) {
		outbound := strings.Replace(outboundJSON(`"tls":{"enabled":true},"transport":{"type":"httpupgrade"}`), `"example.com"`, `"1.2.3.4"`, 1)
		result, err := translateJSON(t, outbound, "127.0.0.1:5000")
		if err != nil {
			t.Fatal(err)
		}
		s := stream(t, result)
		if _, ok := s["tlsSettings"].(map[string]any)["serverName"]; ok {
			t.Fatalf("tlsSettings = %v", s["tlsSettings"])
		}
		if _, ok := s["httpupgradeSettings"].(map[string]any)["host"]; ok {
			t.Fatalf("httpupgradeSettings = %v", s["httpupgradeSettings"])
		}
	})
	t.Run("explicit sni kept", func(t *testing.T) {
		result, err := translateJSON(t, outboundJSON(`"tls":{"enabled":true,"server_name":"sni.com"}`), "127.0.0.1:5000")
		if err != nil {
			t.Fatal(err)
		}
		if got := stream(t, result)["tlsSettings"].(map[string]any)["serverName"]; got != "sni.com" {
			t.Fatalf("serverName = %v", got)
		}
	})
	t.Run("invalid dial", func(t *testing.T) {
		if _, err := translateJSON(t, outboundJSON(""), "127.0.0.1"); err == nil {
			t.Fatal("expected an error for a dial address without a port")
		}
	})
}

func TestTranslateRejects(t *testing.T) {
	cases := map[string]string{
		"http":         `"transport":{"type":"http"}`,
		"quic":         `"transport":{"type":"quic"}`,
		"unknown":      `"transport":{"type":"meek"}`,
		"insecure":     `"tls":{"enabled":true,"insecure":true}`,
		"early header": `"transport":{"type":"ws","max_early_data":2048,"early_data_header_name":"X-Early"}`,
	}
	for name, members := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := translateJSON(t, outboundJSON(members), ""); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestMergeJSON(t *testing.T) {
	dst := map[string]any{"a": map[string]any{"x": 1, "list": []any{1, 2}}, "b": "keep"}
	mergeJSON(dst, map[string]any{"a": map[string]any{"y": 2, "list": []any{3}}, "c": true})
	want := map[string]any{"a": map[string]any{"x": 1, "y": 2, "list": []any{3}}, "b": "keep", "c": true}
	if !reflect.DeepEqual(dst, want) {
		t.Fatalf("merged = %v", dst)
	}
}

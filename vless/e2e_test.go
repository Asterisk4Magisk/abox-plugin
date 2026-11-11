// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"

	// Server side only: the plugin itself never accepts VLESS.
	_ "github.com/xtls/xray-core/proxy/freedom"
	_ "github.com/xtls/xray-core/proxy/vless/inbound"
)

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func startEchoServers(t *testing.T) (tcpAddress, udpAddress string) {
	t.Helper()
	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcpListener.Close() })
	go func() {
		for {
			conn, err := tcpListener.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	udpConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udpConn.Close() })
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, from, err := udpConn.ReadFrom(buffer)
			if err != nil {
				return
			}
			_, _ = udpConn.WriteTo(buffer[:n], from)
		}
	}()
	return tcpListener.Addr().String(), udpConn.LocalAddr().String()
}

type testCertificate struct {
	certPEM, keyPEM string
	sha256         string
	tlsCert        tls.Certificate
}

func newTestCertificate(t *testing.T, name string) testCertificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return testCertificate{certPEM: certPEM, keyPEM: keyPEM, sha256: hex.EncodeToString(sum[:]), tlsCert: pair}
}

func (c testCertificate) xrayCertificates() []any {
	return []any{map[string]any{
		"certificate": strings.Split(strings.TrimSpace(c.certPEM), "\n"),
		"key":         strings.Split(strings.TrimSpace(c.keyPEM), "\n"),
	}}
}

// startTLSTarget is the site a REALITY server borrows its handshake from.
func startTLSTarget(t *testing.T, certificate testCertificate) string {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate.tlsCert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(io.Discard, conn) }()
		}
	}()
	return listener.Addr().String()
}

func x25519Pair(t *testing.T) (private, public string) {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(key.Bytes()), base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
}

func startXrayServer(t *testing.T, flow, decryption string, stream map[string]any) int {
	t.Helper()
	port := freePort(t)
	client := map[string]any{"id": testUUID}
	if flow != "" {
		client["flow"] = flow
	}
	config := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{map[string]any{
			"listen":         "127.0.0.1",
			"port":           port,
			"protocol":       "vless",
			"settings":       map[string]any{"clients": []any{client}, "decryption": decryption},
			"streamSettings": stream,
		}},
		// Freedom blocks private targets by default; the echo servers are loopback.
		"outbounds": []any{map[string]any{"protocol": "freedom", "settings": map[string]any{
			"finalRules": []any{map[string]any{"action": "allow"}}}}},
	}
	content, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := serial.DecodeJSONConfig(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	built, err := decoded.Build()
	if err != nil {
		t.Fatalf("server config: %v", err)
	}
	instance, err := core.New(built)
	if err != nil {
		t.Fatal(err)
	}
	if err = instance.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return port
}

// startCountingForwarder stands in for the core's loopback mapping inbound.
func startCountingForwarder(t *testing.T, target string) (string, *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	count := new(atomic.Int64)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			count.Add(1)
			go func() {
				defer conn.Close()
				upstream, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer upstream.Close()
				go func() { _, _ = io.Copy(upstream, conn) }()
				_, _ = io.Copy(conn, upstream)
			}()
		}
	}()
	return listener.Addr().String(), count
}

func startPlugin(t *testing.T, outbound, dial string) string {
	t.Helper()
	var parsed Outbound
	if err := json.Unmarshal([]byte(outbound), &parsed); err != nil {
		t.Fatal(err)
	}
	config := &Config{Listen: "127.0.0.1:" + strconv.Itoa(freePort(t)), Dial: dial, LogLevel: "warn", Outbound: parsed}
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	instance, err := newInstance(config)
	if err != nil {
		t.Fatalf("plugin instance: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return config.Listen
}

func socksHandshake(t *testing.T, conn net.Conn, command byte, target string) *net.UDPAddr {
	t.Helper()
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil || reply[1] != 0 {
		t.Fatalf("socks greeting: %v %v", reply, err)
	}
	host, portText, _ := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portText)
	request := []byte{5, command, 0, 1}
	request = append(request, net.ParseIP(host).To4()...)
	request = binary.BigEndian.AppendUint16(request, uint16(port))
	if _, err := conn.Write(request); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 10)
	if _, err := io.ReadFull(conn, header); err != nil {
		t.Fatalf("socks reply: %v", err)
	}
	if header[1] != 0 {
		t.Fatalf("socks request rejected: %d", header[1])
	}
	return &net.UDPAddr{IP: net.IP(header[4:8]), Port: int(binary.BigEndian.Uint16(header[8:10]))}
}

func checkTCP(t *testing.T, socks, target string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", socks, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	socksHandshake(t, conn, 1, target)
	payload := []byte("hello over vless")
	if _, err = conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	echoed := make([]byte, len(payload))
	if _, err = io.ReadFull(conn, echoed); err != nil {
		t.Fatalf("tcp echo: %v", err)
	}
	if !bytes.Equal(echoed, payload) {
		t.Fatalf("tcp echo = %q", echoed)
	}
}

func checkUDP(t *testing.T, socks, target string) {
	t.Helper()
	control, err := net.DialTimeout("tcp", socks, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(15 * time.Second))
	relay := socksHandshake(t, control, 3, "0.0.0.0:0")
	if relay.IP.IsUnspecified() {
		relay.IP = net.IPv4(127, 0, 0, 1)
	}
	conn, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	host, portText, _ := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portText)
	packet := []byte{0, 0, 0, 1}
	packet = append(packet, net.ParseIP(host).To4()...)
	packet = binary.BigEndian.AppendUint16(packet, uint16(port))
	payload := []byte("udp over vless")
	packet = append(packet, payload...)
	buffer := make([]byte, 2048)
	// The first datagram can race the session setup; retry a few times.
	for attempt := 0; attempt < 5; attempt++ {
		if _, err = conn.Write(packet); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := conn.Read(buffer)
		if err != nil {
			continue
		}
		if n < 10 || !bytes.Equal(buffer[10:n], payload) {
			t.Fatalf("udp echo = %q", buffer[:n])
		}
		return
	}
	t.Fatal("no udp echo")
}

func TestEndToEnd(t *testing.T) {
	tcpEcho, udpEcho := startEchoServers(t)
	certificate := newTestCertificate(t, "vless.test")
	realityTarget := startTLSTarget(t, newTestCertificate(t, "reality.test"))
	realityPrivate, realityPublic := x25519Pair(t)
	encryptionPrivate, encryptionPublic := x25519Pair(t)
	serverTLS := map[string]any{"certificates": certificate.xrayCertificates(), "alpn": []any{"h2", "http/1.1"}}
	clientTLS := `"tls":{"enabled":true,"server_name":"vless.test","pinned_peer_cert_sha256":"` + certificate.sha256 + `"}`

	cases := []struct {
		name, flow, decryption string
		server                 map[string]any
		client                 string
	}{
		{name: "raw", server: map[string]any{"network": "raw"}},
		{
			name:   "ws",
			server: map[string]any{"network": "websocket", "wsSettings": map[string]any{"path": "/ws"}},
			client: `"transport":{"type":"ws","path":"/ws","headers":{"Host":"ws.test"}}`,
		},
		{
			name:   "grpc",
			server: map[string]any{"network": "grpc", "grpcSettings": map[string]any{"serviceName": "svc"}},
			client: `"transport":{"type":"grpc","service_name":"svc"}`,
		},
		{
			name:   "httpupgrade",
			server: map[string]any{"network": "httpupgrade", "httpupgradeSettings": map[string]any{"path": "/up"}},
			client: `"transport":{"type":"httpupgrade","path":"/up"}`,
		},
		{
			name:   "xhttp packet-up",
			server: map[string]any{"network": "xhttp", "xhttpSettings": map[string]any{"path": "/x", "mode": "auto"}},
			client: `"transport":{"type":"xhttp","path":"/x","mode":"packet-up"}`,
		},
		{
			name:   "xhttp stream-one tls",
			server: map[string]any{"network": "xhttp", "security": "tls", "tlsSettings": serverTLS, "xhttpSettings": map[string]any{"path": "/x", "mode": "auto"}},
			client: clientTLS + `,"transport":{"type":"xhttp","path":"/x","mode":"stream-one"}`,
		},
		{
			name:   "tls pinned",
			server: map[string]any{"network": "raw", "security": "tls", "tlsSettings": serverTLS},
			client: clientTLS,
		},
		{
			name:   "vision tls",
			flow:   "xtls-rprx-vision",
			server: map[string]any{"network": "raw", "security": "tls", "tlsSettings": serverTLS},
			client: `"flow":"xtls-rprx-vision",` + clientTLS,
		},
		{
			name: "reality vision",
			flow: "xtls-rprx-vision",
			server: map[string]any{"network": "raw", "security": "reality", "realitySettings": map[string]any{
				"target": realityTarget, "serverNames": []any{"reality.test"}, "privateKey": realityPrivate, "shortIds": []any{"0123"},
			}},
			client: `"flow":"xtls-rprx-vision","tls":{"enabled":true,"server_name":"reality.test","utls":{"enabled":true,"fingerprint":"chrome"},` +
				`"reality":{"enabled":true,"public_key":"` + realityPublic + `","short_id":"0123","spider_x":"/"}}`,
		},
		{
			name:       "vless encryption",
			decryption: "mlkem768x25519plus.native.600s." + encryptionPrivate,
			server:     map[string]any{"network": "raw"},
			client:     `"encryption":"mlkem768x25519plus.native.0rtt.` + encryptionPublic + `"`,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			decryption := test.decryption
			if decryption == "" {
				decryption = "none"
			}
			port := startXrayServer(t, test.flow, decryption, test.server)
			outbound := strings.Replace(outboundJSON(test.client), `"server":"example.com","server_port":443`,
				fmt.Sprintf(`"server":"127.0.0.1","server_port":%d`, port), 1)
			socks := startPlugin(t, outbound, "")
			checkTCP(t, socks, tcpEcho)
			checkUDP(t, socks, udpEcho)
		})
	}

	t.Run("dial mapping", func(t *testing.T) {
		port := startXrayServer(t, "", "none", map[string]any{"network": "websocket", "wsSettings": map[string]any{"path": "/ws"}})
		mapping, count := startCountingForwarder(t, fmt.Sprintf("127.0.0.1:%d", port))
		// Never resolvable: every connection must take the mapping address.
		outbound := strings.Replace(outboundJSON(`"transport":{"type":"ws","path":"/ws"}`), `"server":"example.com"`, `"server":"vless.invalid"`, 1)
		socks := startPlugin(t, outbound, mapping)
		checkTCP(t, socks, tcpEcho)
		checkUDP(t, socks, udpEcho)
		if count.Load() == 0 {
			t.Fatal("no connection went through the mapping address")
		}
	})
}

func TestTranslatedConfigsBuild(t *testing.T) {
	_, realityPublic := x25519Pair(t)
	cases := map[string]string{
		"mkcp finalmask": `"transport":{"type":"mkcp","header_type":"wechat-video","seed":"s","mtu":1350,"tti":20},"xray_finalmask":{"tcp":[{"type":"fragment","settings":{"packets":"tlshello","length":"100-200","delay":"10-20"}}]}`,
		"raw http header": `"transport":{"type":"raw","header_type":"http","host":"x.com","path":"/a"}`,
		"grpc multi":      `"transport":{"type":"grpc","service_name":"svc","authority":"a.com","multi_mode":true}`,
		"xhttp extra":     `"transport":{"type":"xhttp","path":"/x","mode":"packet-up","extra":{"xPaddingBytes":"100-1000"}}`,
		"reality spx":     `"tls":{"enabled":true,"server_name":"r.test","reality":{"enabled":true,"public_key":"` + realityPublic + `","short_id":"01","spider_x":"/s"}}`,
		"stream override": `"transport":{"type":"ws","path":"/ws"},"xray_stream_settings":{"sockopt":{"tcpFastOpen":true}}`,
	}
	for name, members := range cases {
		t.Run(name, func(t *testing.T) {
			// Xray rejects plaintext vless to a public address, so the cases
			// without TLS or encryption use a private server.
			content := strings.Replace(outboundJSON(members), `"server":"example.com"`, `"server":"10.0.0.1"`, 1)
			var outbound Outbound
			if err := json.Unmarshal([]byte(content), &outbound); err != nil {
				t.Fatal(err)
			}
			config := &Config{Listen: "127.0.0.1:1080", Outbound: outbound}
			if _, err := buildXrayConfig(config); err != nil {
				t.Fatalf("build: %v", err)
			}
		})
	}
}

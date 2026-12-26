// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	sudokut "github.com/metacubex/mihomo/transport/sudoku"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/protocol/socks"
)

// testServer is a minimal Sudoku server built from the same transport
// package the Mihomo inbound uses: forward, mux and UoT sessions.
type testServer struct {
	listener net.Listener
	key      string
}

func startTestServer(t *testing.T, mode string) *testServer {
	t.Helper()
	privateKey, publicKey, err := sudokut.GenKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	config := sudokut.DefaultConfig()
	config.Key = publicKey
	if mode == "" {
		config.DisableHTTPMask = true
	} else {
		config.HTTPMaskMode = mode
	}
	tables, err := sudokut.NewServerTablesWithCustomPatterns(publicKey, "prefer_entropy", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	config.Table = tables[0]
	tunnel := sudokut.NewHTTPMaskTunnelServer(config)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				stream, cfg, done, err := tunnel.WrapConn(raw)
				if err != nil {
					_ = raw.Close()
					return
				}
				if done {
					return
				}
				conn, meta, err := sudokut.ServerHandshake(stream, cfg)
				if err != nil {
					_ = stream.Close()
					return
				}
				session, err := sudokut.ReadServerSession(conn, meta)
				if err != nil {
					_ = conn.Close()
					return
				}
				switch session.Type {
				case sudokut.SessionTypeTCP:
					relayTo(conn, session.Target)
				case sudokut.SessionTypeMultiplex:
					mux, err := sudokut.AcceptMultiplexServer(conn)
					if err != nil {
						_ = conn.Close()
						return
					}
					defer mux.Close()
					for {
						stream, target, err := mux.AcceptTCP()
						if err != nil {
							return
						}
						go relayTo(stream, target)
					}
				case sudokut.SessionTypeUoT:
					serveUoT(sudokut.NewUoTPacketConn(conn))
				default:
					_ = conn.Close()
				}
			}()
		}
	}()
	return &testServer{listener: listener, key: privateKey}
}

func relayTo(conn net.Conn, target string) {
	defer conn.Close()
	remote, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return
	}
	defer remote.Close()
	go func() { _, _ = io.Copy(remote, conn); _ = remote.Close() }()
	_, _ = io.Copy(conn, remote)
}

// serveUoT forwards every datagram through one local UDP socket.
func serveUoT(conn *sudokut.UoTPacketConn) {
	defer conn.Close()
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return
	}
	defer udp.Close()
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, from, err := udp.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			if _, err = conn.WriteTo(buffer[:n], from); err != nil {
				return
			}
		}
	}()
	buffer := make([]byte, 65535)
	for {
		n, destination, err := conn.ReadFrom(buffer)
		if err != nil {
			return
		}
		_, _ = udp.WriteTo(buffer[:n], destination)
	}
}

func startEchoServers(t *testing.T) (tcp, udp string) {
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
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udpConn.Close() })
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, from, err := udpConn.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			_, _ = udpConn.WriteToUDP(buffer[:n], from)
		}
	}()
	return tcpListener.Addr().String(), udpConn.LocalAddr().String()
}

// startMapping stands in for the core's loopback mapping inbound: it counts
// connections and forwards them to the real server.
func startMapping(t *testing.T, server string) (string, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var count atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			count.Add(1)
			go relayTo(conn, server)
		}
	}()
	return listener.Addr().String(), &count
}

func startPlugin(t *testing.T, raw string) string {
	t.Helper()
	config, err := parseConfig([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	logger := newLogger(levelSilent)
	client, err := newClient(config)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listenSocks(ctx, config.Listen, client, logger)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.serve() }()
	t.Cleanup(func() {
		cancel()
		_ = server.Close()
		<-done
		_ = client.Close()
	})
	return server.Addr().String()
}

func checkTCP(t *testing.T, socksAddress, target string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", socksAddress, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err = socks.ClientHandshake5(conn, 1, M.ParseSocksaddr(target), "", ""); err != nil {
		t.Fatal("socks connect: ", err)
	}
	payload := bytes.Repeat([]byte("sudoku-plugin "), 4096)
	go func() { _, _ = conn.Write(payload) }()
	received := make([]byte, len(payload))
	if _, err = io.ReadFull(conn, received); err != nil {
		t.Fatal("read echo: ", err)
	}
	if !bytes.Equal(received, payload) {
		t.Fatal("tcp echo mismatch")
	}
}

func checkUDP(t *testing.T, socksAddress, target string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", socksAddress, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	response, err := socks.ClientHandshake5(conn, 3, M.Socksaddr{}, "", "")
	if err != nil {
		t.Fatal("socks udp associate: ", err)
	}
	udp, err := net.DialUDP("udp", nil, response.Bind.UDPAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	_ = udp.SetDeadline(time.Now().Add(15 * time.Second))
	destination := M.ParseSocksaddr(target)
	for i := range 3 {
		payload := []byte(fmt.Sprintf("datagram-%d", i))
		packet := buf.NewSize(3 + M.SocksaddrSerializer.AddrPortLen(destination) + len(payload))
		packet.Extend(3)
		if err = M.SocksaddrSerializer.WriteAddrPort(packet, destination); err != nil {
			t.Fatal(err)
		}
		_, _ = packet.Write(payload)
		if _, err = udp.Write(packet.Bytes()); err != nil {
			t.Fatal(err)
		}
		packet.Release()
		reply := make([]byte, 2048)
		n, err := udp.Read(reply)
		if err != nil {
			t.Fatal("read udp echo: ", err)
		}
		reader := buf.As(reply[:n])
		reader.Advance(3)
		from, err := M.SocksaddrSerializer.ReadAddrPort(reader)
		if err != nil {
			t.Fatal(err)
		}
		if from.String() != destination.String() || !bytes.Equal(reader.Bytes(), payload) {
			t.Fatalf("udp echo mismatch: from %s payload %q", from, reader.Bytes())
		}
	}
}

func pluginConfig(t *testing.T, outbound map[string]any, extra map[string]any) string {
	t.Helper()
	config := map[string]any{"listen": "127.0.0.1:0", "log_level": "silent", "outbound": outbound}
	for key, value := range extra {
		config[key] = value
	}
	content, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestEndToEnd(t *testing.T) {
	tcpEcho, udpEcho := startEchoServers(t)
	modes := []struct {
		name       string
		serverMode string
		outbound   map[string]any
	}{
		{"plain", "", map[string]any{"httpmask": map[string]any{"disable": true}}},
		// Mihomo only consumes the legacy HTTP header in legacy server mode.
		{"legacy", "legacy", map[string]any{"httpmask": map[string]any{"mode": "legacy"}}},
		{"stream", "auto", map[string]any{"httpmask": map[string]any{"mode": "stream"}}},
		{"poll", "auto", map[string]any{"httpmask": map[string]any{"mode": "poll"}}},
		{"ws", "auto", map[string]any{"httpmask": map[string]any{"mode": "ws"}}},
	}
	for _, mode := range modes {
		for _, multiplex := range []string{"off", "on"} {
			t.Run(mode.name+"/mux-"+multiplex, func(t *testing.T) {
				server := startTestServer(t, mode.serverMode)
				mapping, count := startMapping(t, server.listener.Addr().String())
				outbound := map[string]any{
					"type": "sudoku",
					"tag":  "proxy",
					// Never resolvable: every dial must take the mapping override.
					"server":      "sudoku.invalid",
					"server_port": 443,
					"key":         server.key,
					"multiplex":   multiplex,
				}
				for key, value := range mode.outbound {
					outbound[key] = value
				}
				socksAddress := startPlugin(t, pluginConfig(t, outbound, map[string]any{"dial": mapping}))
				checkTCP(t, socksAddress, tcpEcho)
				checkUDP(t, socksAddress, udpEcho)
				if count.Load() == 0 {
					t.Fatal("no connection went through the mapping override")
				}
			})
		}
	}
}

func TestConnectFailureIsReported(t *testing.T) {
	server := startTestServer(t, "")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unreachable := closed.Addr().String()
	_ = closed.Close()
	outbound := map[string]any{
		"server":      "127.0.0.1",
		"server_port": server.listener.Addr().(*net.TCPAddr).Port,
		"key":         server.key,
		"httpmask":    map[string]any{"disable": true},
	}
	socksAddress := startPlugin(t, pluginConfig(t, outbound, map[string]any{"dial": unreachable}))
	conn, err := net.DialTimeout("tcp", socksAddress, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	_, err = socks.ClientHandshake5(conn, 1, M.ParseSocksaddr("127.0.0.1:9"), "", "")
	if err == nil {
		t.Fatal("connect through an unreachable server succeeded")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("connect failure was not reported: ", err)
	}
}

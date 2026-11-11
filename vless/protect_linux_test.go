// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// startProtectServer answers like the core's protect socket and counts the
// sockets it receives.
func startProtectServer(t *testing.T, reply byte) (string, *atomic.Int32) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "protect.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var count atomic.Int32
	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			var payload [1]byte
			oob := make([]byte, syscall.CmsgSpace(4))
			_, oobn, _, _, err := conn.ReadMsgUnix(payload[:], oob)
			if err == nil {
				messages, _ := syscall.ParseSocketControlMessage(oob[:oobn])
				for index := range messages {
					fds, _ := syscall.ParseUnixRights(&messages[index])
					for _, fd := range fds {
						count.Add(1)
						_ = syscall.Close(fd)
					}
				}
			}
			_, _ = conn.Write([]byte{reply})
			_ = conn.Close()
		}
	}()
	return path, &count
}

func startProtectedPlugin(t *testing.T, serverPort int, protectPath string) string {
	t.Helper()
	var parsed Outbound
	outbound := strings.Replace(outboundJSON(""), `"server":"example.com","server_port":443`,
		fmt.Sprintf(`"server":"127.0.0.1","server_port":%d`, serverPort), 1)
	if err := json.Unmarshal([]byte(outbound), &parsed); err != nil {
		t.Fatal(err)
	}
	config := &Config{Listen: "127.0.0.1:" + strconv.Itoa(freePort(t)), ProtectPath: protectPath, Outbound: parsed}
	instance, err := newInstance(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = instance.Close()
		registerProtect("")
	})
	return config.Listen
}

func TestProtectedDial(t *testing.T) {
	tcpEcho, _ := startEchoServers(t)
	port := startXrayServer(t, "", "none", map[string]any{"network": "raw"})

	path, count := startProtectServer(t, 1)
	checkTCP(t, startProtectedPlugin(t, port, path), tcpEcho)
	if count.Load() == 0 {
		t.Fatal("no server socket went through the protect socket")
	}
}

func TestRejectedProtectFailsTheDial(t *testing.T) {
	tcpEcho, _ := startEchoServers(t)
	port := startXrayServer(t, "", "none", map[string]any{"network": "raw"})

	rejecting, count := startProtectServer(t, 0)
	socks := startProtectedPlugin(t, port, rejecting)
	conn, err := net.DialTimeout("tcp", socks, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	socksHandshake(t, conn, 1, tcpEcho)
	_, _ = conn.Write([]byte("x"))
	// Xray accepts the SOCKS request first; the outbound dial then fails on
	// the rejected protect and the connection closes without data.
	buffer := make([]byte, 1)
	if _, err = io.ReadFull(conn, buffer); err == nil {
		t.Fatal("data flowed although protect was rejected")
	}
	if count.Load() == 0 {
		t.Fatal("protect socket was never asked")
	}
}

// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

//go:build linux

package main

import (
	"context"
	"net"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// startProtectServer answers like the core's protect socket and records the
// local port of each socket it receives.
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
						if _, err := syscall.Getsockname(fd); err == nil {
							count.Add(1)
						}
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

func TestProtectedDial(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	path, count := startProtectServer(t, 1)
	dialer := newServerDialer("", path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", target.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if count.Load() != 1 {
		t.Fatalf("protected %d sockets, want 1", count.Load())
	}

	rejecting, _ := startProtectServer(t, 0)
	if _, err = newServerDialer("", rejecting).DialContext(ctx, "tcp", target.Addr().String()); err == nil {
		t.Fatal("dial succeeded although protect was rejected")
	}
}

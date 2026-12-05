// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xtls/xray-core/transport/internet"
)

var (
	activeProtection atomic.Pointer[protectConfig]
	registerOnce     sync.Once
	registerErr      error
)

type protectConfig struct {
	path     string
	mappings map[string]bool
}

// registerProtect protects direct server sockets. Loopback mapping listeners
// belong to BOX, which handles the upstream dial for those nodes.
func registerProtect(path string, mappedAddresses ...string) error {
	if path == "" {
		activeProtection.Store(nil)
		return nil
	}
	protection := &protectConfig{path: path, mappings: make(map[string]bool)}
	for _, address := range mappedAddresses {
		host, port, err := net.SplitHostPort(address)
		if ip := net.ParseIP(host); err == nil && ip.IsLoopback() {
			protection.mappings[net.JoinHostPort(ip.String(), port)] = true
		}
	}
	activeProtection.Store(protection)
	registerOnce.Do(func() {
		registerErr = internet.RegisterDialerController(protectControl)
	})
	return registerErr
}

func protectControl(_, address string, conn syscall.RawConn) error {
	protection := activeProtection.Load()
	if protection == nil || protection.mappings[address] {
		return nil
	}
	var protectErr error
	if err := conn.Control(func(fd uintptr) {
		protectErr = protectSocket(protection.path, int(fd))
	}); err != nil {
		return err
	}
	if protectErr != nil {
		// Failing the dial is the only safe outcome: an unprotected socket
		// would route the server connection back into the tunnel.
		return fmt.Errorf("protect: %w", protectErr)
	}
	return nil
}

// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xtls/xray-core/transport/internet"
)

var (
	activeProtectPath atomic.Pointer[string]
	registerOnce      sync.Once
	registerErr       error
)

// registerProtect hands every socket Xray dials to the core's protect socket
// before it connects, so VPN-mode traffic to the server bypasses the tunnel.
// Xray controllers cannot be removed once added, so one controller reads the
// current path; an empty path turns protection off.
func registerProtect(path string) error {
	if path == "" {
		activeProtectPath.Store(nil)
		return nil
	}
	activeProtectPath.Store(&path)
	registerOnce.Do(func() {
		registerErr = internet.RegisterDialerController(protectControl)
	})
	return registerErr
}

func protectControl(_, _ string, conn syscall.RawConn) error {
	path := activeProtectPath.Load()
	if path == nil {
		return nil
	}
	var protectErr error
	if err := conn.Control(func(fd uintptr) {
		protectErr = protectSocket(*path, int(fd))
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

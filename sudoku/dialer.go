// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"context"
	"net"
	"syscall"
	"time"
)

const serverDialTimeout = 10 * time.Second

// serverDialer opens every connection to the Sudoku server: the plain TCP
// transport and all HTTPMask modes go through it.
type serverDialer struct {
	override string
	dialer   net.Dialer
}

func newServerDialer(override, protectPath string) *serverDialer {
	d := &serverDialer{
		override: override,
		dialer:   net.Dialer{Timeout: serverDialTimeout},
	}
	if protectPath != "" {
		d.dialer.Control = func(network, address string, conn syscall.RawConn) error {
			var protectErr error
			err := conn.Control(func(fd uintptr) {
				protectErr = protectSocket(protectPath, int(fd))
			})
			if err != nil {
				return err
			}
			return protectErr
		}
	}
	return d
}

func (d *serverDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.override != "" {
		address = d.override
	}
	return d.dialer.DialContext(ctx, network, address)
}

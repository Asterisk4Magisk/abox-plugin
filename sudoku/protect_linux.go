// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

//go:build linux

package main

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

const protectTimeout = 5 * time.Second

// protectSocket speaks the protect-go protocol the core serves: one socket in
// an SCM_RIGHTS message (with a one-byte payload), one byte back, 1 = protected.
func protectSocket(path string, fd int) error {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("connect protect socket: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(protectTimeout))
	if _, _, err = conn.WriteMsgUnix([]byte{0}, syscall.UnixRights(fd), nil); err != nil {
		return fmt.Errorf("send protect request: %w", err)
	}
	var reply [1]byte
	if _, err = conn.Read(reply[:]); err != nil {
		return fmt.Errorf("read protect reply: %w", err)
	}
	if reply[0] != 1 {
		return errors.New("protect request rejected")
	}
	return nil
}

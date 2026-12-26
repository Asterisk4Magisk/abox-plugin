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

// serverDialer opens every connection to the Sudoku server: TCP, HTTP and QUIC.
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

// listenPacket gives QUIC an unconnected socket. Apply the mapping before
// resolving the server, and protect the descriptor before the first packet.
func (d *serverDialer) listenPacket(ctx context.Context, address string) (net.PacketConn, net.Addr, error) {
	if d.override != "" {
		address = d.override
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, nil, err
	}
	remote, err := net.ResolveUDPAddr("udp", net.JoinHostPort(ips[0].Unmap().String(), port))
	if err != nil {
		return nil, nil, err
	}
	network := "udp6"
	if remote.IP.To4() != nil {
		network = "udp4"
	}
	lc := net.ListenConfig{Control: d.dialer.Control}
	pc, err := lc.ListenPacket(ctx, network, ":0")
	if err != nil {
		return nil, nil, err
	}
	return pc, remote, nil
}

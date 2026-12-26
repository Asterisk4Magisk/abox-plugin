// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"context"
	"net"
	"strconv"
	"strings"

	"github.com/metacubex/mihomo/transport/sudoku"
	"github.com/metacubex/mihomo/transport/sudoku/obfs/httpmask"
)

type client interface {
	dialTCP(context.Context, string) (net.Conn, error)
	dialUDP(context.Context) (net.PacketConn, error)
	Close() error
}

func newClient(config *Config) (client, error) {
	dialer := newServerDialer(config.Dial, config.ProtectPath)
	options := &config.Outbound
	if options.ServerKey != "" {
		return newV2Client(options, dialer)
	}
	base, err := buildProtocolConfig(options)
	if err != nil {
		return nil, err
	}
	c := &v1Client{base: base, dialer: dialer}
	mode := strings.ToLower(strings.TrimSpace(base.HTTPMaskMode))
	c.tunnel = !base.DisableHTTPMask && mode != "" && mode != "legacy"
	if c.tunnel && mode != "ws" && base.MultiplexMode() == "auto" {
		c.pool, err = httpmask.NewTunnelClient(base.ServerAddress, httpmask.TunnelClientOptions{
			TLSEnabled: base.HTTPMaskTLSEnabled, HostOverride: base.HTTPMaskHost, DialContext: dialer.DialContext,
		})
		if err != nil {
			return nil, err
		}
	}
	if base.SessionMuxEnabled() {
		c.mux, err = sudoku.NewMultiplexDialer(c.handshake)
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (o *OutboundOptions) address() string {
	return net.JoinHostPort(o.Server, strconv.Itoa(int(o.ServerPort)))
}

type v1Client struct {
	base   sudoku.ProtocolConfig
	dialer *serverDialer
	tunnel bool
	pool   *httpmask.TunnelClient
	mux    *sudoku.MultiplexDialer
}

func (c *v1Client) handshake(ctx context.Context) (net.Conn, error) {
	cfg := c.base
	if c.tunnel {
		// The tunnel carries the handshake, so skip the legacy HTTP header.
		cfg.DisableHTTPMask = true
		upgrade := func(raw net.Conn) (net.Conn, error) {
			return sudoku.ClientHandshake(raw, &cfg)
		}
		if c.pool != nil {
			conn, err := c.pool.DialTunnel(ctx, httpmask.TunnelDialOptions{
				Mode: cfg.HTTPMaskMode, TLSEnabled: cfg.HTTPMaskTLSEnabled, HostOverride: cfg.HTTPMaskHost,
				PathRoot: cfg.HTTPMaskPathRoot, AuthKey: sudoku.ClientAEADSeed(cfg.Key),
				Upgrade: upgrade, DialContext: c.dialer.DialContext,
			})
			if err != nil {
				c.pool.CloseIdleConnections()
			}
			return conn, err
		}
		return sudoku.DialHTTPMaskTunnel(ctx, cfg.ServerAddress, &c.base, c.dialer.DialContext, upgrade)
	}
	raw, err := c.dialer.DialContext(ctx, "tcp", cfg.ServerAddress)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	conn, err := sudoku.ClientHandshake(raw, &cfg)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

func (c *v1Client) dialTCP(ctx context.Context, destination string) (net.Conn, error) {
	if c.mux != nil {
		return c.mux.Dial(ctx, destination)
	}
	addr, err := sudoku.EncodeAddress(destination)
	if err != nil {
		return nil, err
	}
	conn, err := c.handshake(ctx)
	if err != nil {
		return nil, err
	}
	if err := sudoku.WriteKIPMessage(conn, sudoku.KIPTypeOpenTCP, addr); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (c *v1Client) dialUDP(ctx context.Context) (net.PacketConn, error) {
	conn, err := c.handshake(ctx)
	if err != nil {
		return nil, err
	}
	if err := sudoku.WriteKIPMessage(conn, sudoku.KIPTypeStartUoT, nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return sudoku.NewUoTPacketConn(conn), nil
}

func (c *v1Client) Close() error {
	c.pool.Close()
	return c.mux.Close()
}

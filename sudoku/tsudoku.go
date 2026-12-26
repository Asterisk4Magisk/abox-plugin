// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/metacubex/mihomo/transport/socks5"
	"github.com/metacubex/mihomo/transport/sudoku/tsudoku"
	"github.com/metacubex/mihomo/transport/sudoku/tsudoku/httpht"
	"github.com/metacubex/mihomo/transport/sudoku/tsudoku/session"
	"github.com/metacubex/mihomo/transport/sudoku/tsudoku/sudoku"
)

type v2Client struct {
	transport        *tsudoku.Client
	http             *httpht.Dialer
	tcpQUIC, udpQUIC bool
}

func newV2Client(o *OutboundOptions, d *serverDialer) (*v2Client, error) {
	switch o.UDPMode {
	case "", "on", "off", "force":
	default:
		return nil, errors.New("invalid outbound.udp_mode")
	}
	hs, err := session.NewClient(o.ServerKey, o.Key, o.PaddingRate)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(o.ASCII)) {
	case "", "ascii", "prefer_ascii":
	case "entropy", "prefer_entropy":
		hs.Layout = sudoku.LowEntropy
	default:
		return nil, errors.New("invalid Sudoku v2 table mode")
	}
	conns := o.Conns
	if conns == 0 {
		conns = 2
	}
	if conns < 1 || conns > 256 {
		return nil, errors.New("outbound.conns must be in [1, 256]")
	}
	addr := o.address()
	t := tsudoku.NewClient(hs, conns)
	t.ListenPacket = func(ctx context.Context) (net.PacketConn, net.Addr, error) {
		return d.listenPacket(ctx, addr)
	}
	c := &v2Client{transport: t}
	if !o.HTTPHT.Enable {
		t.Dial = func(ctx context.Context) (net.Conn, error) {
			return d.DialContext(ctx, "tcp", addr)
		}
		c.tcpQUIC = o.UDPMode == "force"
		c.udpQUIC = o.UDPMode != "off"
		return c, nil
	}

	// httpht carries both kinds of traffic. The URL controls Host, SNI and
	// path, while every connection goes to the configured server or mapping.
	prefix := o.HTTPHT.Host
	if prefix == "" {
		prefix = "http://" + addr
	}
	u, err := url.Parse(prefix)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid outbound.httpht.host URL")
	}
	if o.UDPMode == "force" {
		if u.Scheme != "https" {
			return nil, errors.New("HTTP/3 requires an https httpht.host")
		}
		c.http = httpht.NewH3Dialer(prefix, o.ServerKey, nil, func(ctx context.Context, _ string) (net.PacketConn, net.Addr, error) {
			return t.ListenPacket(ctx)
		})
	} else {
		c.http = httpht.NewDialer(prefix, o.ServerKey, nil, func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "tcp", addr)
		})
	}
	t.Dial = func(context.Context) (net.Conn, error) { return c.http.Dial() }
	return c, nil
}

func (c *v2Client) dialTCP(ctx context.Context, destination string) (net.Conn, error) {
	addr := socks5.ParseAddr(destination)
	if addr == nil {
		return nil, errors.New("invalid destination")
	}
	if c.tcpQUIC {
		return c.transport.DialQUICTCP(ctx, addr)
	}
	return c.transport.DialTCP(ctx, addr)
}

func (c *v2Client) dialUDP(ctx context.Context) (net.PacketConn, error) {
	listen := c.transport.ListenUDP
	if c.udpQUIC {
		listen = c.transport.ListenQUICUDP
	}
	datagrams, err := listen(ctx)
	if err != nil {
		return nil, err
	}
	return tsudoku.NewPacketConn(datagrams), nil
}

func (c *v2Client) Close() error {
	err := c.transport.Close()
	if c.http != nil {
		err = errors.Join(err, c.http.Close())
	}
	return err
}

// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"context"
	"errors"
	"net"
	"sync"

	sudokut "github.com/sagernet/sing-box/transport/sudoku"
)

// client opens Sudoku streams and UDP-over-TCP sessions to one server.
type client struct {
	base   sudokut.ProtocolConfig
	pool   *sudokut.HTTPMaskTransportPool
	mux    *sudokut.MuxClient
	logger *logger

	closeOnce sync.Once
	cancel    context.CancelFunc
	muxDone   chan struct{}
}

func newClient(config *Config, logger *logger) (*client, error) {
	base, err := buildProtocolConfig(&config.Outbound)
	if err != nil {
		return nil, err
	}
	c := &client{
		base:   base,
		pool:   new(sudokut.HTTPMaskTransportPool),
		logger: logger,
	}
	c.base.DialContext = newServerDialer(config.Dial, config.ProtectPath).DialContext
	c.base.HTTPMaskTransportPool = c.pool
	if c.base.SessionMuxEnabled() {
		c.mux, err = sudokut.NewMuxClient(&c.base)
		if err != nil {
			_ = c.pool.Close()
			return nil, err
		}
	}
	return c, nil
}

// start keeps the warm mux session alive when multiplex is "on".
func (c *client) start(ctx context.Context) {
	if c.mux == nil {
		return
	}
	ctx, c.cancel = context.WithCancel(ctx)
	c.muxDone = make(chan struct{})
	go func() {
		defer close(c.muxDone)
		ready, reported := false, false
		c.mux.Maintain(ctx, func(err error) {
			if err == nil {
				if !ready {
					c.logger.Info("mux session ready")
				}
				ready, reported = true, false
				return
			}
			if !reported {
				c.logger.Warn("mux session unavailable: ", err)
			}
			ready, reported = false, true
		})
	}()
}

func (c *client) dialTCP(ctx context.Context, destination string) (net.Conn, error) {
	if c.mux != nil {
		return c.mux.Dial(ctx, destination)
	}
	config := c.base
	config.TargetAddress = destination
	return sudokut.Dial(ctx, &config)
}

func (c *client) dialUDP(ctx context.Context) (*sudokut.UoTPacketConn, error) {
	config := c.base
	conn, err := sudokut.DialUDPOverTCP(ctx, &config)
	if err != nil {
		return nil, err
	}
	return sudokut.NewUoTPacketConn(conn), nil
}

func (c *client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		if c.cancel != nil {
			c.cancel()
		}
		if c.mux != nil {
			err = c.mux.Close()
		}
		if c.muxDone != nil {
			<-c.muxDone
		}
		err = errors.Join(err, c.pool.Close())
	})
	return err
}

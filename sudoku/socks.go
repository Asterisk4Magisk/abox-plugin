// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	std_bufio "bufio"
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/protocol/socks"
)

// socksServer is the loopback SOCKS4/5 inbound the core talks to: CONNECT
// becomes a Sudoku stream, UDP ASSOCIATE a datagram association.
type socksServer struct {
	ctx      context.Context
	client   client
	logger   *logger
	listener net.Listener
}

func listenSocks(ctx context.Context, address string, client client, logger *logger) (*socksServer, error) {
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	return &socksServer{ctx: ctx, client: client, logger: logger, listener: listener}, nil
}

func (s *socksServer) Addr() net.Addr { return s.listener.Addr() }

// serve accepts until the listener closes.
func (s *socksServer) serve() error {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			// Resource exhaustion and the like: keep serving, do not spin.
			s.logger.Error("accept: ", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handle(conn)
	}
}

// handle runs one client connection; the handlers below are called
// synchronously and return when the relay ends.
func (s *socksServer) handle(conn net.Conn) {
	source := M.SocksaddrFromNet(conn.RemoteAddr())
	err := socks.HandleConnectionEx(s.ctx, conn, std_bufio.NewReader(conn), nil, s, nil, 0, source, func(error) {})
	if err != nil {
		_ = conn.Close()
		if !isClosed(err) {
			s.logger.Debug("socks handshake from ", source, ": ", err)
		}
	}
}

// NewConnectionEx serves one CONNECT.
func (s *socksServer) NewConnectionEx(ctx context.Context, conn net.Conn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	remote, err := s.client.dialTCP(ctx, destination.String())
	if err != nil {
		s.logger.Warn("connect ", destination, ": ", err)
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	}
	s.logger.Debug("connect ", destination)
	if err = N.ReportConnHandshakeSuccess(conn, remote); err != nil {
		_ = remote.Close()
		_ = conn.Close()
		onClose(err)
		return
	}
	err = bufio.CopyConn(ctx, conn, remote)
	if err != nil && !isClosed(err) {
		s.logger.Debug("relay ", destination, ": ", err)
	}
	onClose(err)
}

// NewPacketConnectionEx serves one UDP ASSOCIATE with its own datagram stream.
func (s *socksServer) NewPacketConnectionEx(ctx context.Context, conn N.PacketConn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	packetConn, err := s.client.dialUDP(ctx)
	if err != nil {
		s.logger.Warn("udp associate: ", err)
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	}
	remote := &sudokuPacketConn{ExtendedPacketConn: bufio.ExtendedPacketConn{PacketConn: packetConn}}
	s.logger.Debug("udp associate from ", source)
	if err = N.ReportPacketConnHandshakeSuccess(conn, remote); err != nil {
		_ = remote.Close()
		_ = conn.Close()
		onClose(err)
		return
	}
	err = bufio.CopyPacketConn(ctx, conn, remote)
	if err != nil && !isClosed(err) {
		s.logger.Debug("udp relay: ", err)
	}
	onClose(err)
}

// Keep SOCKS domain destinations intact. ExtendedPacketConn's default
// WritePacket converts them to IP-only net.UDPAddr values.
type sudokuPacketConn struct {
	bufio.ExtendedPacketConn
}

func (c *sudokuPacketConn) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	defer buffer.Release()
	_, err := c.WriteTo(buffer.Bytes(), destination)
	return err
}

func (s *socksServer) Close() error { return s.listener.Close() }

func isClosed(err error) bool {
	return errors.Is(err, io.EOF) || E.IsClosedOrCanceled(err)
}

//go:build androidvpn && (android || linux)

package androidvpn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/waiter"

	"tgbalancer/internal/mtproto"
)

// Supported is true in Android VPN builds (-tags androidvpn).
const Supported = true

const (
	defaultMTU            uint32      = 1500
	nicID                 tcpip.NICID = 1
	tcpReceiveWindowSize  int         = 2 * 1024 * 1024 // 2 MiB window for high-speed media downloads
	maxInFlightHandshakes int         = 512
)

// Run starts the Android TUN VPN packet processor. If TunSockPath is specified,
// it accepts the Android VpnService TUN file descriptor via Unix SCM_RIGHTS
// (supporting clean VPN restart/rebind); otherwise it uses TunFD directly.
func Run(ctx context.Context, opts Options, bridgeFn BridgeFunc, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	mtu := opts.MTU
	if mtu < 576 || mtu > 65535 {
		mtu = defaultMTU
	}

	if opts.TunSockPath != "" {
		return serveUnixFDSocket(ctx, opts.TunSockPath, mtu, bridgeFn, logger)
	}
	if opts.TunFD >= 0 {
		return serveTunFD(ctx, opts.TunFD, mtu, bridgeFn, logger)
	}
	return errors.New("androidvpn: either TunSockPath or TunFD must be set")
}

// serveUnixFDSocket listens on a local Unix socket so Android's TgVpnService
// can securely hand over ParcelFileDescriptor.fileDescriptor via SCM_RIGHTS.
func serveUnixFDSocket(ctx context.Context, sockPath string, mtu uint32, bridgeFn BridgeFunc, logger *slog.Logger) error {
	_ = os.Remove(sockPath)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listen android tun unix socket %q: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(sockPath)
	}()

	stopClose := context.AfterFunc(ctx, func() {
		_ = ln.Close()
	})
	defer stopClose()

	logger.Info("Android VPN TUN socket ready", "sock", sockPath, "mtu", mtu)

	var (
		activeCancel context.CancelFunc
		activeDone   chan struct{}
	)
	stopActive := func() {
		if activeCancel != nil {
			activeCancel()
			<-activeDone
			activeCancel = nil
			activeDone = nil
		}
	}
	defer stopActive()

	for {
		uconn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			logger.Warn("Android TUN socket accept error", "err", err)
			continue
		}

		fd, err := receiveFD(uconn)
		if err != nil {
			logger.Warn("Failed to receive TUN fd over SCM_RIGHTS", "err", err)
			_ = uconn.Close()
			continue
		}
		// Send 1-byte ACK to Android TgVpnService confirming TUN fd handoff.
		_, _ = uconn.Write([]byte{0x00})
		_ = uconn.Close()

		// Stop any prior TUN loop before attaching the fresh fd.
		stopActive()

		tunCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		activeCancel = cancel
		activeDone = done

		go func(tunFD int) {
			defer close(done)
			if err := serveTunFD(tunCtx, tunFD, mtu, bridgeFn, logger); err != nil && tunCtx.Err() == nil {
				logger.Warn("Android TUN loop exited", "err", err)
			}
		}(fd)
	}
}

func receiveFD(conn *net.UnixConn) (int, error) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	rawFile, err := conn.File()
	if err != nil {
		return -1, err
	}
	defer rawFile.Close()

	buf := make([]byte, 16)
	oob := make([]byte, syscall.CmsgSpace(4))
	_, oobn, _, _, err := syscall.Recvmsg(int(rawFile.Fd()), buf, oob, 0)
	if err != nil {
		return -1, fmt.Errorf("recvmsg: %w", err)
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return -1, fmt.Errorf("parse control msg: %w", err)
	}
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err == nil && len(fds) > 0 {
			return fds[0], nil
		}
	}
	return -1, errors.New("no file descriptor found in SCM_RIGHTS message")
}

func serveTunFD(ctx context.Context, tunFD int, mtu uint32, bridgeFn BridgeFunc, logger *slog.Logger) error {
	tunFile := os.NewFile(uintptr(tunFD), "android-tun")
	if tunFile == nil {
		return fmt.Errorf("invalid tun fd %d", tunFD)
	}
	defer tunFile.Close()

	linkEP := channel.New(1024, mtu, "")
	defer linkEP.Close()

	netStack, err := newNetstack(ctx, linkEP, bridgeFn, logger)
	if err != nil {
		return err
	}
	defer netStack.Close()

	stopClose := context.AfterFunc(ctx, func() {
		linkEP.Close()
		_ = tunFile.Close()
	})
	defer stopClose()

	logger.Info("Android VPN netstack active", "fd", tunFD, "mtu", mtu)

	var wg sync.WaitGroup
	wg.Add(2)

	// 1. TUN -> gVisor netstack (inbound packets from Android Telegram apps)
	go func() {
		defer wg.Done()
		pktBuf := make([]byte, int(mtu)+64)
		for {
			n, err := tunFile.Read(pktBuf)
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
					logger.Debug("TUN read stopped", "err", err)
				}
				return
			}
			if n < 20 {
				continue
			}

			var proto tcpip.NetworkProtocolNumber
			switch pktBuf[0] >> 4 {
			case 4:
				proto = header.IPv4ProtocolNumber
			case 6:
				proto = header.IPv6ProtocolNumber
			default:
				continue
			}

			view := buffer.NewViewWithData(pktBuf[:n])
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
				Payload: buffer.MakeWithView(view),
			})
			linkEP.InjectInbound(proto, pkt)
			pkt.DecRef()
		}
	}()

	// 2. gVisor netstack -> TUN (outbound packets back to Android Telegram apps)
	go func() {
		defer wg.Done()
		for {
			pkt := linkEP.ReadContext(ctx)
			if pkt == nil {
				return
			}
			raw := pkt.ToView().AsSlice()
			_, err := tunFile.Write(raw)
			pkt.DecRef()
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, os.ErrClosed) {
					logger.Debug("TUN write stopped", "err", err)
				}
				return
			}
		}
	}()

	wg.Wait()
	return nil
}

func newNetstack(ctx context.Context, linkEP stack.LinkEndpoint, bridgeFn BridgeFunc, logger *slog.Logger) (*stack.Stack, error) {
	s := stack.New(stack.Options{
		NetworkProtocols: []stack.NetworkProtocolFactory{
			ipv4.NewProtocol,
			ipv6.NewProtocol,
		},
		TransportProtocols: []stack.TransportProtocolFactory{
			tcp.NewProtocol,
		},
	})

	// Enable TCP SACK for fast recovery & high throughput on mobile networks.
	sackOpt := tcpip.TCPSACKEnabled(true)
	if err := s.SetTransportProtocolOption(tcp.ProtocolNumber, &sackOpt); err != nil {
		s.Close()
		return nil, fmt.Errorf("enable TCP SACK: %v", err)
	}

	if err := s.CreateNIC(nicID, linkEP); err != nil {
		s.Close()
		return nil, fmt.Errorf("create NIC: %v", err)
	}
	if err := s.SetPromiscuousMode(nicID, true); err != nil {
		s.Close()
		return nil, fmt.Errorf("promiscuous mode: %v", err)
	}
	if err := s.SetSpoofing(nicID, true); err != nil {
		s.Close()
		return nil, fmt.Errorf("spoofing mode: %v", err)
	}

	s.SetRouteTable([]tcpip.Route{
		{Destination: header.IPv4EmptySubnet, NIC: nicID},
		{Destination: header.IPv6EmptySubnet, NIC: nicID},
	})

	var connWG sync.WaitGroup
	fwd := tcp.NewForwarder(s, tcpReceiveWindowSize, maxInFlightHandshakes, func(r *tcp.ForwarderRequest) {
		id := r.ID()
		destHost := id.LocalAddress.String()
		if !mtproto.IsTelegramHost(destHost) {
			r.Complete(true) // Reject non-Telegram traffic with clean TCP RST
			return
		}

		var wq waiter.Queue
		ep, tcpErr := r.CreateEndpoint(&wq)
		if tcpErr != nil {
			r.Complete(true)
			return
		}
		r.Complete(false)

		ep.SocketOptions().SetKeepAlive(true)
		ep.SocketOptions().SetDelayOption(false) // TCP_NODELAY

		conn := gonet.NewTCPConn(&wq, ep)
		connWG.Add(1)
		go func() {
			defer connWG.Done()
			defer conn.Close()
			bridgeFn(ctx, conn, destHost)
		}()
	})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, fwd.HandlePacket)

	_ = logger
	return s, nil
}

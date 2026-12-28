package androidvpn

import (
	"context"
	"errors"
	"net"
)

// ErrUnsupported indicates VPN TUN mode is compiled only for Android builds.
var ErrUnsupported = errors.New("VPN TUN mode is only available in Android builds (-tags androidvpn)")

// Options configures the Android-only TUN VPN engine.
type Options struct {
	TunSockPath string
	TunFD       int
	MTU         uint32
}

// BridgeFunc handles a single accepted Telegram TCP connection from the TUN interface.
type BridgeFunc func(ctx context.Context, conn net.Conn, destHost string)

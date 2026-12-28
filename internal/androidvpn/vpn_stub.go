//go:build !androidvpn

package androidvpn

import (
	"context"
	"log/slog"
)

// Supported is false on non-Android builds (Windows and desktop/server Linux).
const Supported = false

// Run is a stub on non-Android builds.
func Run(_ context.Context, _ Options, _ BridgeFunc, _ *slog.Logger) error {
	return ErrUnsupported
}

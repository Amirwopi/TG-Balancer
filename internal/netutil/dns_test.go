package netutil

import "testing"

func TestInitPlatformDNSSafe(t *testing.T) {
	// Ensure InitPlatformDNS executes cleanly without panicking on the host OS.
	_ = InitPlatformDNS()
}

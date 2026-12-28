//go:build !android && !linux

package netutil

// InitPlatformDNS is a no-op on platforms where Go uses the native OS resolver directly.
func InitPlatformDNS() []string {
	return nil
}

//go:build linux

package platform

import (
	"net"
	"testing"
	"time"
)

func TestVerifyLoopbackPeerOwnerRealListeners(t *testing.T) {
	run := func(t *testing.T, addr string) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if addr == "[::1]:0" {
				t.Skipf("IPv6 loopback unavailable: %v", err)
			}
			t.Fatalf("listen %s: %v", addr, err)
		}
		defer ln.Close()

		accepted := make(chan net.Conn, 1)
		go func() {
			c, err := ln.Accept()
			if err == nil {
				accepted <- c
			}
		}()

		conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatalf("dial %s: %v", ln.Addr(), err)
		}
		defer conn.Close()
		t.Cleanup(func() {
			select {
			case s := <-accepted:
				_ = s.Close()
			default:
			}
		})

		if err := VerifyLoopbackPeerOwner(conn.LocalAddr(), conn.RemoteAddr()); err != nil {
			t.Fatalf("VerifyLoopbackPeerOwner failed for own-uid %s listener: %v", addr, err)
		}
	}

	t.Run("ipv4_loopback", func(t *testing.T) { run(t, "127.0.0.1:0") })
	t.Run("ipv6_loopback", func(t *testing.T) { run(t, "[::1]:0") })
}

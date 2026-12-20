package platform

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func formatProcIP(ip net.IP, isIPv6 bool) string {
	var b []byte
	if isIPv6 {
		b = ip.To16()
	} else {
		b = ip.To4()
	}
	var sb strings.Builder
	for i := 0; i < len(b); i += 4 {
		w := binary.NativeEndian.Uint32(b[i : i+4])
		fmt.Fprintf(&sb, "%08X", w)
	}
	return sb.String()
}

func procPeerRowInode(sl int, locIP net.IP, locPort uint16, remIP net.IP, remPort uint16, isIPv6 bool, state, uid, inode string) string {
	return fmt.Sprintf("  %d: %s:%04X %s:%04X %s 00000000:00000000 00:00000000 00000000 %s 0 %s",
		sl, formatProcIP(locIP, isIPv6), locPort, formatProcIP(remIP, isIPv6), remPort, state, uid, inode)
}

func procPeerRow(sl int, locIP net.IP, locPort uint16, remIP net.IP, remPort uint16, isIPv6 bool, state, uid string) string {
	return procPeerRowInode(sl, locIP, locPort, remIP, remPort, isIPv6, state, uid, "12345")
}

func TestEvaluatePeerSocketOwner(t *testing.T) {
	const hdr = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	const selfUID = 1000
	const srvPort = uint16(8786)
	const cliPort = uint16(54321)

	v4IP := net.IPv4(127, 0, 0, 1)
	v4Local := netip.MustParseAddrPort("127.0.0.1:54321")
	v4Remote := netip.MustParseAddrPort("127.0.0.1:8786")

	v6IP := net.IPv6loopback
	v6Local := netip.MustParseAddrPort("[::1]:54321")
	v6Remote := netip.MustParseAddrPort("[::1]:8786")
	v6LocalZoned := netip.AddrPortFrom(netip.MustParseAddr("::1%lo"), cliPort)
	v6RemoteZoned := netip.AddrPortFrom(netip.MustParseAddr("::1%lo"), srvPort)

	v4MappedLoopback := net.IP{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 127, 0, 0, 1}

	cases := []struct {
		name      string
		tcp       string
		tcp6      string
		local     netip.AddrPort
		remote    netip.AddrPort
		wantState peerVerifyState
		errSub    string
	}{
		{
			name:      "own_uid_accepted_server_row",
			tcp:       hdr + procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "01", "1000") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyOK,
		},
		{
			name:      "root_accepted_server_row",
			tcp:       hdr + procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "01", "0") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyOK,
		},
		{
			name:      "root_unaccepted_inode_zero_is_pending",
			tcp:       hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "0", "0") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyPending,
		},
		{
			name:      "foreign_uid_inode_zero_refused_immediately",
			tcp:       hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "951", "0") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
			errSub:    "uid 951",
		},
		{
			name:      "foreign_uid_951_refused",
			tcp:       hdr + procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "01", "951") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
			errSub:    "uid 951",
		},
		{
			name:      "syn_recv_foreign_uid_refused",
			tcp:       hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "03", "1001", "0") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
			errSub:    "uid 1001",
		},
		{
			name:      "time_wait_only_pending",
			tcp:       hdr + procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "06", "1000") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyPending,
		},
		{
			name:      "client_side_row_only_pending",
			tcp:       hdr + procPeerRow(0, v4IP, cliPort, v4IP, srvPort, false, "01", "1000") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyPending,
		},
		{
			name:      "v4_connection_matched_via_v4_mapped_tcp6_row",
			tcp:       hdr,
			tcp6:      hdr + procPeerRow(0, v4MappedLoopback, srvPort, v4MappedLoopback, cliPort, true, "01", "1000") + "\n",
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyOK,
		},
		{
			name:      "ipv6_loopback_with_zone_matched",
			tcp:       hdr,
			tcp6:      hdr + procPeerRow(0, v6IP, srvPort, v6IP, cliPort, true, "01", "1000") + "\n",
			local:     v6LocalZoned,
			remote:    v6RemoteZoned,
			wantState: peerVerifyOK,
		},
		{
			name: "two_matches_one_foreign_refused",
			tcp: hdr +
				procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "01", "1000") + "\n" +
				procPeerRow(1, v4IP, srvPort, v4IP, cliPort, false, "01", "1002") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
			errSub:    "uid 1002",
		},
		{
			name:      "fewer_than_10_fields_refused",
			tcp:       hdr + fmt.Sprintf("  0: %s:%04X %s:%04X 01 00000000:00000000 00:00000000 00000000 1000 0\n", formatProcIP(v4IP, false), srvPort, formatProcIP(v4IP, false), cliPort),
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
		},
		{
			name:      "malformed_row_fails_closed",
			tcp:       hdr + "  0: badrow\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
		},
		{
			name:      "malformed_uid_on_matching_row_fails_closed",
			tcp:       hdr + procPeerRow(0, v4IP, srvPort, v4IP, cliPort, false, "01", "notanint") + "\n",
			tcp6:      hdr,
			local:     v4Local,
			remote:    v4Remote,
			wantState: peerVerifyRefused,
		},
		{
			name:      "ipv6_plain_loopback_own_uid",
			tcp:       hdr,
			tcp6:      hdr + procPeerRow(0, v6IP, srvPort, v6IP, cliPort, true, "01", "1000") + "\n",
			local:     v6Local,
			remote:    v6Remote,
			wantState: peerVerifyOK,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, err := evaluatePeerSocketOwner(tc.tcp, tc.tcp6, tc.local, tc.remote, selfUID)
			if state != tc.wantState {
				t.Fatalf("state = %v (err=%v), want %v", state, err, tc.wantState)
			}
			if tc.wantState == peerVerifyRefused {
				if err == nil {
					t.Fatal("expected error for peerVerifyRefused, got nil")
				}
				if tc.errSub != "" && !strings.Contains(err.Error(), tc.errSub) {
					t.Fatalf("error %q missing expected substring %q", err.Error(), tc.errSub)
				}
			} else if err != nil {
				t.Fatalf("unexpected error for state %v: %v", state, err)
			}
		})
	}
}

func TestVerifyPeerSocketOwnerWithRetry(t *testing.T) {
	const hdr = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	const selfUID = 1000
	const srvPort = uint16(8786)
	const cliPort = uint16(54321)

	v4IP := net.IPv4(127, 0, 0, 1)
	v4Local := netip.MustParseAddrPort("127.0.0.1:54321")
	v4Remote := netip.MustParseAddrPort("127.0.0.1:8786")

	t.Run("uid_zero_inode_zero_alone_refused_after_wait", func(t *testing.T) {
		reads := 0
		err := verifyPeerSocketOwnerWithRetry(func() (string, string, error) {
			reads++
			return hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "0", "0") + "\n", hdr, nil
		}, v4Local, v4Remote, selfUID, 25*time.Millisecond, 5*time.Millisecond)
		if err == nil {
			t.Fatal("expected timeout refusal for persistent uid 0 / inode 0 row")
		}
		if !strings.Contains(err.Error(), "connection was not accepted within") {
			t.Fatalf("unexpected error: %v", err)
		}
		if reads < 2 {
			t.Fatalf("expected retry reads before timeout, got %d", reads)
		}
	})

	t.Run("foreign_uid_inode_zero_refused_immediately_without_retry", func(t *testing.T) {
		reads := 0
		err := verifyPeerSocketOwnerWithRetry(func() (string, string, error) {
			reads++
			return hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "951", "0") + "\n", hdr, nil
		}, v4Local, v4Remote, selfUID, 200*time.Millisecond, 10*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "uid 951") {
			t.Fatalf("expected immediate foreign-uid refusal, got %v", err)
		}
		if reads != 1 {
			t.Fatalf("expected immediate refusal on first read, got %d reads", reads)
		}
	})

	t.Run("inode_zero_then_accepted_own_uid_succeeds", func(t *testing.T) {
		reads := 0
		err := verifyPeerSocketOwnerWithRetry(func() (string, string, error) {
			reads++
			if reads == 1 {
				return hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "0", "0") + "\n", hdr, nil
			}
			return hdr + procPeerRowInode(0, v4IP, srvPort, v4IP, cliPort, false, "01", "1000", "55555") + "\n", hdr, nil
		}, v4Local, v4Remote, selfUID, 200*time.Millisecond, 5*time.Millisecond)
		if err != nil {
			t.Fatalf("expected success once accepted on second read, got %v", err)
		}
		if reads != 2 {
			t.Fatalf("expected 2 reads, got %d", reads)
		}
	})
}

func TestVerifyLoopbackPeerOwnerSkipsNonLoopback(t *testing.T) {
	local := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 10), Port: 54321}
	remote := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 20), Port: 8786}
	if err := VerifyLoopbackPeerOwner(local, remote); err != nil {
		t.Fatalf("expected non-loopback peer to be skipped without error, got %v", err)
	}
}

func TestAllowMissingTCP6(t *testing.T) {
	if !allowMissingTCP6(os.ErrNotExist, os.ErrNotExist) {
		t.Fatal("expected missing tcp6 + missing /proc/sys/net/ipv6 to be allowed")
	}
	if allowMissingTCP6(os.ErrNotExist, nil) {
		t.Fatal("expected missing tcp6 with existing /proc/sys/net/ipv6 to fail closed")
	}
	if allowMissingTCP6(os.ErrPermission, os.ErrNotExist) {
		t.Fatal("expected non-ENOENT tcp6 error to fail closed")
	}
	if allowMissingTCP6(os.ErrNotExist, errors.New("stat failed")) {
		t.Fatal("expected non-ENOENT ipv6 sysctl stat error to fail closed")
	}
}

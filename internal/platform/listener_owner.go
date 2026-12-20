package platform

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

func tcpAddrToNormalizedAddrPort(addr net.Addr) (netip.AddrPort, error) {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok || tcpAddr == nil {
		return netip.AddrPort{}, fmt.Errorf("expected *net.TCPAddr, got %T", addr)
	}
	ap := tcpAddr.AddrPort()
	if !ap.IsValid() {
		return netip.AddrPort{}, fmt.Errorf("invalid TCP address %v", addr)
	}
	return netip.AddrPortFrom(ap.Addr().WithZone("").Unmap(), ap.Port()), nil
}

type peerSocket struct {
	uid   int
	inode uint64
}

type peerVerifyState int

const (
	peerVerifyPending peerVerifyState = iota
	peerVerifyOK
	peerVerifyRefused
)

// evaluatePeerSocketOwner parses one /proc/net/tcp{,6} snapshot for the server-side socket
// matching our connected loopback tuple (row.local == remote && row.remote == local, excluding
// TIME_WAIT):
//   - any row owned by a uid other than selfUID or root (0) refuses immediately (even if inode == 0);
//   - else at least one row with a nonzero inode proves acceptance by selfUID or root;
//   - else (no match, or only inode-0 unaccepted rows) remains pending.
func evaluatePeerSocketOwner(tcpText, tcp6Text string, local, remote netip.AddrPort, selfUID int) (peerVerifyState, error) {
	local = netip.AddrPortFrom(local.Addr().WithZone("").Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().WithZone("").Unmap(), remote.Port())
	port := remote.Port()

	var matched []peerSocket
	v4, err := parseProcNetPeerTable(tcpText, false, local, remote)
	if err != nil {
		return peerVerifyRefused, fmt.Errorf("parse /proc/net/tcp for port %d: %w", port, err)
	}
	matched = append(matched, v4...)

	if tcp6Text != "" {
		v6, err := parseProcNetPeerTable(tcp6Text, true, local, remote)
		if err != nil {
			return peerVerifyRefused, fmt.Errorf("parse /proc/net/tcp6 for port %d: %w", port, err)
		}
		matched = append(matched, v6...)
	}

	var foreign []int
	hasAccepted := false
	for _, s := range matched {
		if s.uid != selfUID && s.uid != 0 {
			if !slices.Contains(foreign, s.uid) {
				foreign = append(foreign, s.uid)
			}
			continue
		}
		if s.inode != 0 {
			hasAccepted = true
		}
	}
	if len(foreign) > 0 {
		slices.Sort(foreign)
		if len(foreign) == 1 {
			return peerVerifyRefused, fmt.Errorf("local ASR listener on port %d is owned by uid %d, not %d; refusing to send audio", port, foreign[0], selfUID)
		}
		strs := make([]string, len(foreign))
		for i, u := range foreign {
			strs[i] = strconv.Itoa(u)
		}
		return peerVerifyRefused, fmt.Errorf("local ASR listener on port %d is owned by uids %s, not %d; refusing to send audio", port, strings.Join(strs, ","), selfUID)
	}
	if hasAccepted {
		return peerVerifyOK, nil
	}
	return peerVerifyPending, nil
}

// verifyPeerSocketOwnerWithRetry repeatedly reads /proc/net/tcp{,6} until the server peer is
// proven accepted by selfUID/root, definitively refused, or timeout expires.
func verifyPeerSocketOwnerWithRetry(
	readTables func() (tcpText, tcp6Text string, err error),
	local, remote netip.AddrPort,
	selfUID int,
	timeout, interval time.Duration,
) error {
	local = netip.AddrPortFrom(local.Addr().WithZone("").Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().WithZone("").Unmap(), remote.Port())
	port := remote.Port()
	deadline := time.Now().Add(timeout)

	for {
		tcpText, tcp6Text, err := readTables()
		if err != nil {
			return err
		}
		state, err := evaluatePeerSocketOwner(tcpText, tcp6Text, local, remote, selfUID)
		switch state {
		case peerVerifyOK:
			return nil
		case peerVerifyRefused:
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("cannot verify local ASR peer on port %d: connection was not accepted within %s", port, timeout)
		}
		time.Sleep(interval)
	}
}

func parseProcNetPeerTable(data string, isIPv6 bool, local, remote netip.AddrPort) ([]peerSocket, error) {
	var sockets []peerSocket
	lines := strings.Split(data, "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if i == 0 && strings.HasPrefix(line, "sl") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			return nil, fmt.Errorf("malformed proc net row %q", line)
		}
		rowLocal, err := parseProcNetAddrPort(fields[1], isIPv6)
		if err != nil {
			return nil, fmt.Errorf("malformed local address %q: %w", fields[1], err)
		}
		rowRemote, err := parseProcNetAddrPort(fields[2], isIPv6)
		if err != nil {
			return nil, fmt.Errorf("malformed remote address %q: %w", fields[2], err)
		}
		// Skip TIME_WAIT (06) sockets; inspect active server-side states (e.g. ESTABLISHED 01, SYN_RECV 03).
		if strings.EqualFold(fields[3], "06") {
			continue
		}
		if rowLocal != remote || rowRemote != local {
			continue
		}
		uid, err := strconv.Atoi(fields[7])
		if err != nil || uid < 0 {
			return nil, fmt.Errorf("malformed uid %q on port %d", fields[7], remote.Port())
		}
		inode, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("malformed inode %q on port %d", fields[9], remote.Port())
		}
		sockets = append(sockets, peerSocket{uid: uid, inode: inode})
	}
	return sockets, nil
}

func parseProcNetAddrPort(field string, isIPv6 bool) (netip.AddrPort, error) {
	addrHex, portHex, ok := strings.Cut(field, ":")
	if !ok || addrHex == "" || portHex == "" {
		return netip.AddrPort{}, errors.New("missing address or port")
	}
	pVal, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("invalid port %q: %w", portHex, err)
	}
	addr, err := parseProcNetAddr(addrHex, isIPv6)
	if err != nil {
		return netip.AddrPort{}, err
	}
	return netip.AddrPortFrom(addr, uint16(pVal)), nil
}

func parseProcNetAddr(addrHex string, isIPv6 bool) (netip.Addr, error) {
	wantHexLen := 8
	if isIPv6 {
		wantHexLen = 32
	}
	if len(addrHex) != wantHexLen {
		return netip.Addr{}, fmt.Errorf("unexpected hex length %d (want %d)", len(addrHex), wantHexLen)
	}
	if _, err := hex.DecodeString(addrHex); err != nil {
		return netip.Addr{}, err
	}
	if !isIPv6 {
		w, err := strconv.ParseUint(addrHex, 16, 32)
		if err != nil {
			return netip.Addr{}, err
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(w))
		return netip.AddrFrom4(b), nil
	}
	var b [16]byte
	for i := 0; i < 4; i++ {
		w, err := strconv.ParseUint(addrHex[i*8:(i+1)*8], 16, 32)
		if err != nil {
			return netip.Addr{}, err
		}
		binary.NativeEndian.PutUint32(b[i*4:(i+1)*4], uint32(w))
	}
	return netip.AddrFrom16(b).Unmap(), nil
}

// allowMissingTCP6 reports whether a /proc/net/tcp6 read error may be treated as "no IPv6
// sockets": only when both /proc/net/tcp6 and /proc/sys/net/ipv6 do not exist (IPv6 absent
// from the kernel). All other cases fail closed.
func allowMissingTCP6(tcp6Err, ipv6SysErr error) bool {
	return errors.Is(tcp6Err, os.ErrNotExist) && errors.Is(ipv6SysErr, os.ErrNotExist)
}

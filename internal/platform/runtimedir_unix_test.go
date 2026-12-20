//go:build linux || darwin

package platform

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateRuntimeDir(t *testing.T) {
	base := shortTempDir(t)

	// Valid 0700 directory created from scratch
	good := filepath.Join(base, "good")
	if err := ValidateRuntimeDir(good); err != nil {
		t.Fatalf("expected valid runtime dir creation: %v", err)
	}

	// Unsafe 0755 pre-existing directory must be refused without chmodding it
	wide := filepath.Join(base, "wide")
	if err := os.Mkdir(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRuntimeDir(wide); err == nil {
		t.Fatal("expected ValidateRuntimeDir to reject 0755 directory")
	}
	info, err := os.Lstat(wide)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("ValidateRuntimeDir must not chmod pre-existing directory, got %04o", info.Mode().Perm())
	}

	// Symlink must be refused
	link := filepath.Join(base, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRuntimeDir(link); err == nil {
		t.Fatal("expected ValidateRuntimeDir to reject symlink")
	}

	// Validation failure on an unsafe dir must NOT be classified as host-absent
	if _, err := sendHostPaste(filepath.Join(wide, "host.sock"), "stop-token", "hi"); err == nil || IsHostAbsentErr(err) {
		t.Fatalf("unsafe parent dir must fail validation without reporting host absent: %v", err)
	}
}

func TestListenUnixSecureRefusesRegularFileAndLiveSocket(t *testing.T) {
	dir := shortTempDir(t)

	// Regular file at socket path must NEVER be unlinked
	regPath := filepath.Join(dir, "not-a-sock")
	if err := os.WriteFile(regPath, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ln, err := ListenUnixSecure(regPath); err == nil {
		_ = ln.Close()
		t.Fatal("expected ListenUnixSecure to refuse regular file")
	}
	data, err := os.ReadFile(regPath)
	if err != nil || string(data) != "precious" {
		t.Fatalf("regular file was modified or removed: data=%q err=%v", string(data), err)
	}

	// Live socket must not be displaced and must keep accepting connections
	sock := filepath.Join(dir, "live.sock")
	ln, err := ListenUnixSecure(sock)
	if err != nil {
		t.Fatalf("first ListenUnixSecure: %v", err)
	}
	defer ln.Close()

	if ln2, err := ListenUnixSecure(sock); err == nil {
		_ = ln2.Close()
		t.Fatal("expected second ListenUnixSecure to refuse displacing live socket")
	}
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatalf("original live socket must remain dialable after rejected takeover: %v", err)
	}
	_ = c.Close()

	// Lock exclusivity check
	lock1, err := AcquireDaemonLock(sock)
	if err != nil {
		t.Fatalf("first AcquireDaemonLock: %v", err)
	}
	defer lock1.Close()

	if lock2, err := AcquireDaemonLock(sock); err == nil {
		_ = lock2.Close()
		t.Fatal("expected second AcquireDaemonLock to fail while lock is held")
	}
}

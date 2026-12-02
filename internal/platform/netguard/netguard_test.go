package netguard_test

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

func TestDeniedAddresses(t *testing.T) {
	denied := []string{
		"127.0.0.1", "127.255.255.254", "::1",
		"10.1.2.3", "172.16.0.1", "172.31.0.1", "192.168.1.1",
		"169.254.169.254", "fe80::1",
		"100.64.0.1", "100.127.255.254",
		"0.0.0.0", "::",
		"::ffff:10.0.0.1", "::ffff:127.0.0.1", "::ffff:169.254.169.254",
		"fd00::1", "fc00::1",
		"224.0.0.1", "239.255.255.250", "ff02::1",
		"255.255.255.255",
		// IPv4 wrapped in IPv6 prefixes Unmap does not unwrap: denied outright
		"64:ff9b::a00:1", "64:ff9b::101:101", "64:ff9b:1::a00:1", "2002:a00:1::1", "2002:101:101::1", "::a00:1", "::101:101", "::ffff:0:a00:1", "::ffff:0:101:101",
		// reserved IPv4 ranges
		"0.0.0.1", "0.255.255.255", "192.0.0.1", "198.18.0.1", "198.19.255.255", "240.0.0.1", "255.255.255.254",
		// zoned IPv6: the zone is ignored
		"::%eth0", "::1%lo0", "64:ff9b::a00:1%eth0", "2002:a00:1::1%1", "::a00:1%x", "::ffff:0:a00:1%eth0", "fd00::1%eth0",
		// Teredo and site-local
		"2001::1", "2001:0:ffff::1", "fec0::1", "feff::1",
	}
	for _, a := range denied {
		if !netguard.Denied(netip.MustParseAddr(a)) {
			t.Errorf("%s allowed", a)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "172.32.0.1", "100.128.0.1", "198.20.0.1", "192.0.1.1", "2606:4700::1111", "2001:4860:4860::8888", "2001:4860::1", "2001:1::1", "fe00::1", "64:ff9c::1", "2003::1", "::ffff:1.1.1.1"}
	for _, a := range allowed {
		if netguard.Denied(netip.MustParseAddr(a)) {
			t.Errorf("%s denied", a)
		}
	}
	if !netguard.Denied(netip.Addr{}) {
		t.Error("the zero address is allowed")
	}
}

func TestControlJudgesTheDialledAddress(t *testing.T) {
	for _, addr := range []string{
		"127.0.0.1:443", "[::1]:80", "[::ffff:10.0.0.1]:80", "0.0.0.0:80", "[::]:80", "[fe80::1%eth0]:80",
		"[::%lo0]:80", "[64:ff9b::a00:1%eth0]:80", "[2002:a00:1::1%1]:80", "[::a00:1%x]:80", "[2001::1]:443", "[fec0::1]:80",
	} {
		err := netguard.Control("tcp", addr, nil)
		if err == nil || err.Error() != "destination address is not allowed" || !errors.Is(err, netguard.ErrDenied) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	if err := netguard.Control("tcp4", "1.1.1.1:443", nil); err != nil {
		t.Fatal(err)
	}
	if err := netguard.Control("tcp6", "[2606:4700::1111]:443", nil); err != nil {
		t.Fatal(err)
	}
	// an address that is not an IP and port is refused, not let through
	if err := netguard.Control("tcp", "localhost:80", nil); !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("unparsable: %v", err)
	}
}

func TestDialerIsGuarded(t *testing.T) {
	d := netguard.Dialer(3*time.Second, 7*time.Second)
	if d.Timeout != 3*time.Second || d.KeepAlive != 7*time.Second || d.Control == nil {
		t.Fatalf("%+v", d)
	}
	if err := d.Control("tcp", "[::%lo0]:80", nil); !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("control: %v", err)
	}
	if _, err := d.Dial("tcp", "127.0.0.1:9"); !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("dial: %v", err)
	}
}

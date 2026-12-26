//go:build integration

package pgtest

import (
	"net"
	"strconv"
	"testing"
)

// FreePort picks a port for a server that listens on every interface and is called on 127.0.0.1.
// A wildcard listen alone is not enough: on macOS it succeeds while another program holds the
// same port on 127.0.0.1, and that program then gets the test's requests.
func FreePort(t *testing.T) int {
	t.Helper()
	const attempts = 20
	var err error
	for range attempts {
		var ln net.Listener
		ln, err = net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // G102: the server binds every interface; the port probe must match it
		if err != nil {
			continue
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if err = portFree(port); err == nil {
			return port
		}
	}
	t.Fatalf("pgtest: no port free on 0.0.0.0 and 127.0.0.1 in %d attempts: %v", attempts, err)
	return 0
}

// portFree reports why the port cannot be used. One listener is closed before the next opens:
// Linux refuses a loopback listen while the wildcard one is open.
func portFree(port int) error {
	for _, host := range []string{"0.0.0.0", "127.0.0.1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return err
		}
		if err := ln.Close(); err != nil {
			return err
		}
	}
	return nil
}

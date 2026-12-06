//go:build !linux

package upstream

import "testing"

const setsSocketOption = false

// Outside Linux there is no TCP_USER_TIMEOUT: the dialer leaves the socket alone and still dials.
func TestTheUserTimeoutIsANoOpOutsideLinux(t *testing.T) {
	rc := &recordingConn{}
	if err := setUserTimeout(rc, userTimeout); err != nil || rc.controlled() {
		t.Fatalf("err %v, touched %v", err, rc.controlled())
	}
	if dialLocal(t) == nil {
		t.Fatal("no connection")
	}
}

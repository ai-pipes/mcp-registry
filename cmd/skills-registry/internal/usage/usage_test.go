package usage

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorfIsAUsageError(t *testing.T) {
	err := Errorf("unexpected argument %q", "b")
	var u *Error
	if !errors.As(fmt.Errorf("wrapped: %w", err), &u) {
		t.Fatalf("%v is not a *usage.Error", err)
	}
	if u.Msg != `unexpected argument "b"` || err.Error() != u.Msg {
		t.Fatalf("Msg = %q, Error() = %q", u.Msg, err.Error())
	}
}

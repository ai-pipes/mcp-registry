package infra_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
)

func TestSHA256Hasher(t *testing.T) {
	h := infra.SHA256Hasher{}
	for in, want := range map[string]string{
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	} {
		if got := h.SHA256([]byte(in)); got != want {
			t.Errorf("SHA256(%q) = %s, want %s", in, got, want)
		}
	}
}

package infra

import (
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func TestPolicyIsStoredInItsDocumentedShape(t *testing.T) {
	user := "33333333-3333-4333-8333-333333333333"
	cases := map[string]struct {
		in   domain.Policy
		want string
	}{
		"open": {domain.DefaultPolicy(), `{"visibility":{"kind":"all"},"publishers":{"kind":"all"},"review":"none"}`},
		"reviewed": {domain.Policy{
			Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}},
			Publishers: kernel.Access{Kind: kernel.AccessAll},
			Review:     domain.ReviewRequired,
			Reviewers:  kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"leads"}, Users: []string{user}},
		}, `{"visibility":{"kind":"groups","groups":["dev"]},"publishers":{"kind":"all"},"review":"required","reviewers":{"kind":"groups","groups":["leads"],"users":["` + user + `"]}}`},
	}
	for name, tc := range cases {
		raw, err := encodePolicy(&tc.in)
		if err != nil || string(raw) != tc.want {
			t.Fatalf("%s: encode = %s, %v; want %s", name, raw, err, tc.want)
		}
		back, err := decodePolicy(raw)
		if err != nil || back == nil || !reflect.DeepEqual(*back, tc.in) {
			t.Fatalf("%s: decode = %+v, %v; want %+v", name, back, err, tc.in)
		}
	}
}

func TestNoOwnPolicyIsNull(t *testing.T) {
	if raw, err := encodePolicy(nil); raw != nil || err != nil {
		t.Fatalf("encode(nil) = %s, %v", raw, err)
	}
	for _, raw := range []string{"", "null", " null "} {
		if p, err := decodePolicy([]byte(raw)); p != nil || err != nil {
			t.Fatalf("decode(%q) = %+v, %v", raw, p, err)
		}
	}
}

func TestDecodePolicyRefusesAShapeTheDomainCannotHold(t *testing.T) {
	for _, raw := range []string{
		`[1]`,
		`{"visibility":{"kind":"some"},"publishers":{"kind":"all"},"review":"none"}`,
		`{"visibility":{"kind":"all"},"publishers":{},"review":"none"}`,
		`{"visibility":{"kind":"all"},"publishers":{"kind":"all"},"review":"maybe"}`,
		`{"visibility":{"kind":"all"},"publishers":{"kind":"all"},"review":"required"}`,
	} {
		if p, err := decodePolicy([]byte(raw)); err == nil {
			t.Errorf("decode(%s) = %+v, want an error", raw, p)
		}
	}
}

func TestIsUUIDAcceptsOnlyTheCanonicalForm(t *testing.T) {
	for id, want := range map[string]bool{
		GeneralFolderID:                        true,
		"ABCDEF01-2345-6789-ABCD-EF0123456789": true,
		"abcdef0123456789abcdef0123456789":     false,
		"not-a-uuid":                           false,
		"":                                     false,
	} {
		if isUUID(id) != want {
			t.Errorf("isUUID(%q) = %v", id, !want)
		}
	}
}

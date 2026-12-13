package app

import "testing"

// The running server never holds a nil People port: the wiring takes identity's service, and
// refuses to be built without it.
func TestArtifactsWiringPeopleAreIdentitys(t *testing.T) {
	rt := bareRuntime(t)
	id := newIdentityWiring(rt)
	w := newArtifactsWiring(rt, id)
	p, ok := w.deps.People.(artifactsPeople)
	if !ok || p.svc != id.service {
		t.Fatalf("people = %#v, want identity's service", w.deps.People)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a wiring without the identity service")
		}
	}()
	newArtifactsWiring(rt, identityWiring{})
}

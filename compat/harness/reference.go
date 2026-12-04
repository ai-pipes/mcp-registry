//go:build compat

package harness

import "testing"

// ReferenceImage is the reference implementation the suite compares the image under test with on
// the same machine: COMPAT_REFERENCE_IMAGE when set, else the published 2.2.1 pinned by digest
// (defaultReferenceImage; the same notion the -update guard uses). It may be the image under test
// itself.
func ReferenceImage() string { return envOr(referenceImageVar, defaultReferenceImage) }

// ReferenceCLI is the invocation prefix of the reference image's CLI, whatever COMPAT_CLI says about
// the image under test.
func ReferenceCLI() string { return referenceCLI }

// RequireReferenceImage fails the test with a clear message when the reference image is not in the
// local Docker image store. Nothing is pulled here: `make compat-reference` pulls the published
// reference and checks its digest.
func RequireReferenceImage(t *testing.T) string {
	t.Helper()
	image := ReferenceImage()
	if _, err := dockerErr("image", "inspect", "-f", "{{.Id}}", image); err != nil {
		t.Fatalf("the reference image %q is not present locally (%v): pull it with `make compat-reference`, or name another one in %s; vectors, rankings and the upgrade are compared with the reference image on the same machine", image, err, referenceImageVar)
	}
	return image
}

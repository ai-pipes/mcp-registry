package archtest

import "testing"

func TestForeignSchemaIsReported(t *testing.T) {
	v, err := ForeignSchemaRefs("testdata/schema-foreign")
	if err != nil || len(v) != 1 || v[0].Module != "gateway" || v[0].Schema != "identity" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestAModuleReadingTheArtifactsSchemaIsReported(t *testing.T) {
	v, err := ForeignSchemaRefs("testdata/schema-artifacts-foreign")
	if err != nil || len(v) != 1 || v[0].Module != "search" || v[0].Schema != "artifacts" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestOwnAndPlatformSchemasAreAllowed(t *testing.T) {
	v, err := ForeignSchemaRefs("testdata/schema-allowed")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestRepositoryHasNoForeignSchemaRefs(t *testing.T) {
	v, err := ForeignSchemaRefs("../modules")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
	v, err = EEForeignSchemaRefs("../../ee/modules")
	if err != nil || len(v) != 0 {
		t.Fatalf("enterprise modules: got %+v err=%v", v, err)
	}
}

func TestACoreModuleReadingAnEESchemaIsReported(t *testing.T) {
	v, err := ForeignSchemaRefs("testdata/schema-core-refs-ee")
	if err != nil || len(v) != 1 || v[0].Module != "catalog" || v[0].Schema != "ee_platform" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestAnEEModuleOwnsOnlyItsSchema(t *testing.T) {
	v, err := EEForeignSchemaRefs("testdata/schema-ee-foreign")
	if err != nil || len(v) != 3 || v[0].Schema != "identity" || v[1].Schema != "ee_other" || v[2].Schema != "ee_audit_export" {
		t.Fatalf("got %+v err=%v", v, err)
	}
	if v, err := EEForeignSchemaRefs("testdata/schema-ee-allowed"); err != nil || len(v) != 0 {
		t.Fatalf("own, ee_platform and platform: got %+v err=%v", v, err)
	}
	if v, err := EEForeignSchemaRefs("testdata/no-such-dir"); err != nil || len(v) != 0 {
		t.Fatalf("no ee/modules: got %+v err=%v", v, err)
	}
}

func TestImpureStdlibInDomainIsReported(t *testing.T) {
	v, err := ImpureDomainImports("testdata/domain-stdlib")
	if err != nil || len(v) != 1 || v[0].Module != "catalog" || v[0].Import != "net/http" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestPureStdlibInDomainIsAllowed(t *testing.T) {
	v, err := ImpureDomainImports("testdata/domain-stdlib-allowed")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestRepositoryDomainsAreStdlibPure(t *testing.T) {
	v, err := ImpureDomainImports("../modules")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
	v, err = EEImpureDomainImports("../../ee/modules")
	if err != nil || len(v) != 0 {
		t.Fatalf("enterprise modules: got %+v err=%v", v, err)
	}
}

func TestImpureStdlibInAnEEDomainIsReported(t *testing.T) {
	v, err := EEImpureDomainImports("testdata/ee-domain-stdlib")
	if err != nil || len(v) != 1 || v[0].Module != "demo" || v[0].Import != "os" {
		t.Fatalf("got %+v err=%v", v, err)
	}
	if v, err := EEImpureDomainImports("testdata/no-such-dir"); err != nil || len(v) != 0 {
		t.Fatalf("no ee/modules: got %+v err=%v", v, err)
	}
}

func TestEventNamesAreNotSchemaReferences(t *testing.T) {
	v, err := ForeignSchemaRefs("testdata/schema-events")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestIoutilInDomainIsReported(t *testing.T) {
	v, err := ImpureDomainImports("testdata/domain-stdlib-ioutil")
	if err != nil || len(v) != 1 || v[0].Import != "io/ioutil" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestImpureStdlibInKernelIsReported(t *testing.T) {
	v, err := ImpureKernelImports("testdata/kernel-stdlib")
	if err != nil || len(v) != 1 || v[0].Module != "kernel" || v[0].Import != "os" {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

func TestRepositoryKernelIsStdlibPure(t *testing.T) {
	v, err := ImpureKernelImports("../kernel")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %+v err=%v", v, err)
	}
}

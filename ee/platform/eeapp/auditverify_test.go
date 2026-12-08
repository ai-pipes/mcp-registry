// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

func TestReportText(t *testing.T) {
	r := auditapp.Report{
		Sealed: 9, Verified: 5, Pruned: 2, Unsealed: 1,
		Segments: []auditapp.SegmentStatus{
			{FromSeq: 1, Check: auditdomain.SegmentKeyNotGiven},
			{FromSeq: 4, Check: auditdomain.SegmentVerified},
			{FromSeq: 8, Check: auditdomain.SegmentNoHash},
		},
		Problems: []auditapp.Problem{
			{Kind: auditapp.ProblemChangedAnchor},
			{Kind: auditapp.ProblemChangedSegment, Seq: 4},
			{Kind: auditapp.ProblemChangedPruning, PruningID: 3},
			{Kind: auditapp.ProblemChanged, Seq: 5, AuditID: 50},
			{Kind: auditapp.ProblemDeleted, Seq: 6, AuditID: 60},
			{Kind: auditapp.ProblemChainBroken, Seq: 7},
			{Kind: auditapp.ProblemUnsealed, AuditID: 99},
		},
		More: 4,
	}
	want := `sealed: 9
verified: 5
pruned: 2
unsealed: 1
segment 1: not verified: key not given
segment 4: verified
segment 8: not verified: no hash
changed anchor
changed segment from_seq=4
changed pruning id=3
changed seq=5 id=50
deleted seq=6 id=60
chain broken at seq=7
unsealed id=99
... 4 more
`
	if got := reportText(r); got != want {
		t.Fatalf("%s", got)
	}
}

func TestVerifyKeys(t *testing.T) {
	dir := t.TempDir()
	other := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	good := filepath.Join(dir, "old")
	if err := os.WriteFile(good, []byte("  "+other+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envKey, _ := chainKeyBytes(chainKey)
	keys, err := verifyKeys(kernel.NewSecretBytes(envKey), []string{good})
	if err != nil || len(keys) != 2 {
		t.Fatalf("%d %v", len(keys), err)
	}
	ob, _ := base64.StdEncoding.DecodeString(other)
	for _, b := range [][]byte{envKey, ob} {
		if keys[eecrypto.NewChainMAC(kernel.NewSecretBytes(b)).Fingerprint()] == nil {
			t.Fatal("a key is missing")
		}
	}
	if keys, err := verifyKeys(kernel.SecretBytes{}, nil); err != nil || len(keys) != 0 {
		t.Fatalf("%d %v", len(keys), err)
	}
	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("c2hvcnQ="), 0o600); err != nil {
		t.Fatal(err)
	}
	var ce *app.CommandErr
	if _, err := verifyKeys(kernel.SecretBytes{}, []string{bad}); !errors.As(err, &ce) ||
		err.Error() != "--key-file "+bad+": must be base64 of at least 32 bytes (openssl rand -base64 32)" || strings.Contains(err.Error(), "c2hvcnQ") {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	if _, err := verifyKeys(kernel.SecretBytes{}, []string{missing}); !errors.As(err, &ce) || err.Error() != "--key-file "+missing+": cannot be read" {
		t.Fatal(err)
	}
}

func TestVerifyAuditRefusesItsArgumentsBeforeReading(t *testing.T) {
	cmd := auditCommands(kernel.SecretBytes{}, auditapp.Deps{})[0]
	var ue *app.UsageErr
	for _, args := range [][]string{{"--foo"}, {"x"}, {"--key-file"}} {
		if err := cmd.Run(context.Background(), app.CLIIO{}, args); !errors.As(err, &ue) {
			t.Errorf("%v: %v", args, err)
		}
	}
	var ce *app.CommandErr
	if err := cmd.Run(context.Background(), app.CLIIO{}, []string{"--key-file", filepath.Join(t.TempDir(), "none")}); !errors.As(err, &ce) {
		t.Fatal(err)
	}
}

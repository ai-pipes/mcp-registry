// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

// msgChainDoesNotVerify ends verify-audit's output when something was changed, deleted or broken.
const msgChainDoesNotVerify = "the audit chain does not verify"

// auditCommands are the audit export module's commands: verify-audit (GuardNone: it reads only
// the module's tables and the audit log, with keys of its own). envKeys are AUDIT_CHAIN_KEY and
// AUDIT_CHAIN_KEY_PREVIOUS as the CLI's environment gives them (unset ones are skipped).
func auditCommands(envKeys []kernel.SecretBytes, d auditapp.Deps) []app.CLICommand {
	return []app.CLICommand{{Name: "verify-audit", Guard: app.GuardNone, Usage: `  verify-audit [--key-file <path> ...]
      Check the audit chain from its anchor: every sealed record against its seal, sealed records
      gone without a recorded retention run covering them, gaps in the chain, records not sealed
      yet. The keys are AUDIT_CHAIN_KEY, AUDIT_CHAIN_KEY_PREVIOUS and each --key-file (an earlier key in
      base64), for the segments sealed with them. Prints the counts, each segment's state and the
      problems (at most 100 lines). Exit 0 only when every segment verified and nothing was
      changed, deleted or broken (records not sealed yet alone are fine). Works without the
      licence. Writes the audit record audit.verified.
`, Run: func(ctx context.Context, cio app.CLIIO, args []string) error {
		files, err := app.ListOption(args, "key-file")
		if err != nil {
			return err
		}
		keys, err := verifyKeys(envKeys, files)
		if err != nil {
			return err
		}
		r, err := auditapp.Verify(ctx, d, keys)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(cio.Stdout, reportText(r)); err != nil {
			return err
		}
		if r.Failed() {
			return app.CommandError(msgChainDoesNotVerify)
		}
		return nil
	}}}
}

// verifyKeys are the chain keys by fingerprint: the environment's and each file's (its content
// trimmed, by AUDIT_CHAIN_KEY's rule). A refusal names the file, never its content.
func verifyKeys(envKeys []kernel.SecretBytes, files []string) (map[string]auditdomain.MAC, error) {
	keys := map[string]auditdomain.MAC{}
	add := func(b []byte) {
		m := eecrypto.NewChainMAC(kernel.NewSecretBytes(b))
		keys[m.Fingerprint()] = m
	}
	for _, k := range envKeys {
		if k.IsSet() {
			add(k.Reveal())
		}
	}
	for _, path := range files {
		raw, err := readTextFile(path)
		if err != nil {
			return nil, app.CommandError("--key-file " + path + ": cannot be read")
		}
		b, ok := chainKeyBytes(strings.TrimSpace(raw))
		if !ok {
			return nil, app.CommandError("--key-file " + path + ": " + msgChainKeyShape)
		}
		add(b)
	}
	return keys, nil
}

// reportText is verify-audit's output: the counts, the segments, then at most MaxProblems problem
// lines and the number of the others.
func reportText(r auditapp.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "sealed: %d\nverified: %d\npruned: %d\nunsealed: %d\n", r.Sealed, r.Verified, r.Pruned, r.Unsealed)
	for _, s := range r.Segments {
		fmt.Fprintf(&b, "segment %d: %s\n", s.FromSeq, s.Check)
	}
	for _, p := range r.Problems {
		b.WriteString(problemLine(p) + "\n")
	}
	if r.More > 0 {
		fmt.Fprintf(&b, "... %d more\n", r.More)
	}
	return b.String()
}

func problemLine(p auditapp.Problem) string {
	switch p.Kind {
	case auditapp.ProblemChanged:
		return fmt.Sprintf("changed seq=%d id=%d", p.Seq, p.AuditID)
	case auditapp.ProblemDeleted:
		return fmt.Sprintf("deleted seq=%d id=%d", p.Seq, p.AuditID)
	case auditapp.ProblemChainBroken:
		return fmt.Sprintf("chain broken at seq=%d", p.Seq)
	case auditapp.ProblemChangedPruning:
		return fmt.Sprintf("changed pruning id=%d", p.PruningID)
	case auditapp.ProblemChangedSegment:
		return fmt.Sprintf("changed segment from_seq=%d", p.Seq)
	case auditapp.ProblemChangedAnchor:
		return "changed anchor"
	default:
		return fmt.Sprintf("unsealed id=%d", p.AuditID)
	}
}

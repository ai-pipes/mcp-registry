// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

// msgChainDoesNotVerify ends verify-audit's output when something was changed, deleted or broken.
const msgChainDoesNotVerify = "the audit chain does not verify"

// auditCommands are the audit export module's commands, both GuardNone (they read only the
// module's tables and the audit log, with keys of their own): verify-audit and
// audit-export-status. envKeys are AUDIT_CHAIN_KEY and AUDIT_CHAIN_KEY_PREVIOUS as the CLI's
// environment gives them (unset ones are skipped); d.Configured the sinks it configures.
func auditCommands(envKeys []kernel.SecretBytes, d auditapp.Deps) []app.CLICommand {
	return []app.CLICommand{verifyAuditCommand(envKeys, d), auditExportStatusCommand(d)}
}

// auditExportStatusCommand is audit-export-status: the chain's end and every sink's state.
func auditExportStatusCommand(d auditapp.Deps) app.CLICommand {
	return app.CLICommand{Name: "audit-export-status", Guard: app.GuardNone, Usage: `  audit-export-status
      Show the audit chain's last seq, the records not sealed yet and the current segment, then
      for each sink (webhook, syslog, stdout) whether this environment configures it, its
      position, how many sealed records it is behind, its last success, the start of its failing
      streak and its last error label. Works without the licence.
`, Run: func(ctx context.Context, cio app.CLIIO, args []string) error {
		if len(args) != 0 {
			return app.UsageError("audit-export-status takes no arguments")
		}
		st, err := auditapp.ExportStatus(ctx, d)
		if err != nil {
			return err
		}
		_, err = io.WriteString(cio.Stdout, statusText(st))
		return err
	}}
}

// statusText is audit-export-status's output: the chain line, then one line per sink; "-" stands
// for what is not known (no segment yet, a sink with no stored row, no time, no error).
func statusText(st auditapp.Status) string {
	var b strings.Builder
	segment, keyed := "-", "no key"
	if st.SegmentFrom != nil {
		segment = strconv.FormatInt(*st.SegmentFrom, 10)
	}
	if st.Keyed {
		keyed = "key"
	}
	fmt.Fprintf(&b, "chain: last seq %d, unsealed %d, segment %s (%s)\n", st.LastSeq, st.Unsealed, segment, keyed)
	for _, s := range st.Sinks {
		configured, position, behind, lastError := "not configured", "-", "-", "-"
		if s.Configured {
			configured = "configured"
		}
		if s.Known {
			position, behind = strconv.FormatInt(s.Position, 10), strconv.FormatInt(s.Behind, 10)
		}
		if s.LastError != "" {
			lastError = s.LastError
		}
		fmt.Fprintf(&b, "%s: %s, position %s, behind %s, last success %s, failing since %s, last error %s\n",
			s.Name, configured, position, behind, timeOrDash(s.LastSuccess), timeOrDash(s.FailingSince), lastError)
	}
	return b.String()
}

func timeOrDash(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// verifyAuditCommand is verify-audit.
func verifyAuditCommand(envKeys []kernel.SecretBytes, d auditapp.Deps) app.CLICommand {
	return app.CLICommand{Name: "verify-audit", Guard: app.GuardNone, Usage: `  verify-audit [--key-file <path> ...]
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
	}}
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

package app

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idhttp "github.com/ai-pipes/mcp-registry/internal/modules/identity/http"
)

// linkLineMax is the longest line `ecosystem link` reads.
const linkLineMax = 512

const (
	msgEcosystemUsage = "use ecosystem link (the link string on stdin), ecosystem unlink or ecosystem status"
	msgLinkLine       = "stdin must hold the link string from the agents registry: one line of at most 512 bytes"
	msgUnlinkedHere   = "warning: the agents registry did not answer: the link is broken here only"
)

func (w identityWiring) ecosystemCommand() CLICommand {
	return CLICommand{
		Name: "ecosystem", Usage: `  ecosystem link | unlink | status
      The link to an agents registry. link reads the link string the registry gave from stdin
      (one line) and needs CALL_TOKEN_* unset; unlink breaks the link; status prints it as JSON.
`,
		Guard: GuardWarn,
		// Only link seals a secret.
		GuardFor: func(args []string) KeyGuard {
			if len(args) > 0 && args[0] == "link" {
				return GuardRefuse
			}
			return GuardWarn
		},
		Run: w.ecosystem,
	}
}

// ecosystem is `ecosystem link|unlink|status`: each prints the status as one JSON line. No
// argument is ever quoted back: a link string passed there by mistake holds a code.
func (w identityWiring) ecosystem(ctx context.Context, cio CLIIO, args []string) error {
	if len(args) != 1 {
		return UsageError(msgEcosystemUsage)
	}
	var status idapp.EcosystemStatus
	var err error
	switch args[0] {
	case "status":
		status, err = idapp.GetEcosystemStatus(ctx, w.deps)
	case "unlink":
		status, err = idapp.UnlinkEcosystem(ctx, w.deps, nil)
	case "link":
		var link kernel.Secret
		if link, err = readLinkString(ctx, cio); err == nil {
			status, err = idapp.LinkEcosystem(ctx, w.deps, link, nil)
		}
	default:
		return UsageError(msgEcosystemUsage)
	}
	if err != nil {
		return err
	}
	if status.RemoteFailed {
		_, _ = io.WriteString(cio.Stderr, msgUnlinkedHere+"\n")
	}
	line, err := json.Marshal(idhttp.EcosystemStatusViewOf(status))
	if err != nil {
		return err
	}
	out(cio, string(line))
	return nil
}

// readLinkString is the link string of stdin, typed without echo on a terminal. A value that is
// not one is a bad invocation, and no part of it is repeated.
func readLinkString(ctx context.Context, cio CLIIO) (kernel.Secret, error) {
	cio.Stdin = io.LimitReader(cio.Stdin, linkLineMax+3) // the line, its ending and one byte more
	typed, err := readSecretInput(ctx, cio)
	if err != nil {
		return kernel.Secret{}, err
	}
	line := stripNewline(typed)
	if len(line) > linkLineMax || strings.ContainsAny(line, "\r\n") {
		return kernel.Secret{}, UsageError(msgLinkLine)
	}
	if _, derr := domain.ParseLinkString(line); derr != nil {
		return kernel.Secret{}, UsageError(msgLinkLine)
	}
	return kernel.NewSecret(line), nil
}

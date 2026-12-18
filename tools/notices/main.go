// Command notices regenerates the licence files under third_party/, which the Go image ships in
// /usr/share/licenses/mcp-registry/ next to THIRD_PARTY_NOTICES (the hand-written overview).
// Run from the repository root:
//
//	go run ./tools/notices go                  third_party/go/NOTICES: every Go module linked into
//	                                           cmd/mcp-registry (build tag onnx, linux/amd64 and
//	                                           linux/arm64) with its licence files, and the Go
//	                                           standard library's licence; offline once the module
//	                                           cache holds the modules (go mod download)
//	go run ./tools/notices cli                 third_party/cli/NOTICES: every Go module linked into
//	                                           cmd/skills-registry (CGO_ENABLED=0, the six release
//	                                           platforms of make cli-dist) with its licence files, and
//	                                           the Go standard library's licence; a release asset
//	go run ./tools/notices web                 third_party/web/NOTICES: the production npm packages
//	                                           of the web UI (pnpm licenses list --prod --filter
//	                                           @mcp/web) with their licence files; needs pnpm install
//	go run ./tools/notices rust <checkout>     third_party/tokenizers/NOTICES: the Rust crates linked
//	                                           into libtokenizers.a, from a checkout of
//	                                           github.com/daulet/tokenizers at the pinned tag; needs
//	                                           git and cargo (cargo fetches the crate sources)
//	go run ./tools/notices onnxruntime         third_party/onnxruntime/{LICENSE,ThirdPartyNotices.txt,
//	                                           SOURCE}: ONNX Runtime's licence and third-party notices
//	                                           from the PyPI wheel pinned in pins.env, SHA-256 verified
//	go run ./tools/notices code-runner <monty checkout> <jco checkout>
//	                                           ee/code-runner/third_party/{npm,monty,jco-node-fs}/
//	                                           NOTICES: the code runner image's npm packages
//	                                           (installed for linux x64 and arm64 in a temporary copy
//	                                           of the workspace), the Rust crates of Monty's worker
//	                                           binary and Node addon, from a checkout of
//	                                           github.com/pydantic/monty at the version
//	                                           ee/code-runner/package.json pins, and those of the
//	                                           jco-node-fs addon, from a checkout of
//	                                           github.com/bytecodealliance/jco at the tag
//	                                           jco-node-fs-v<the version npm/NOTICES names>; judged
//	                                           by codeRunnerPolicy, written only if it passes
//
// Nothing here runs at image build time: the files are committed, and tools/notices tests keep them
// current (the Go list exactly, the others against the pins and the web client's dependencies).
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "go":
		err = writeGo(".")
	case "cli":
		err = writeCLI(".")
	case "web":
		err = writeWeb(".")
	case "rust":
		if len(os.Args) != 3 {
			usage()
		}
		err = writeRust(".", os.Args[2])
	case "onnxruntime":
		err = writeONNXRuntime(".")
	case "code-runner":
		if len(os.Args) != 4 {
			usage()
		}
		err = writeCodeRunner(".", os.Args[2], os.Args[3])
	default:
		usage()
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func usage() {
	_, _ = fmt.Fprintln(os.Stderr, "usage: go run ./tools/notices go | cli | web | rust <tokenizers checkout> | onnxruntime | code-runner <monty checkout> <jco checkout>")
	os.Exit(2)
}

package app

import (
	"fmt"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// Limits of one artifact's files.
const (
	maxFileBytes     = 1_048_576
	maxArtifactBytes = 10_485_760
	maxFiles         = 500
	binarySniffBytes = 8192
)

// FileInput is one file of a submission: its path as the client wrote it and its bytes.
type FileInput struct {
	Path  string
	Bytes []byte
}

func limitExceeded(message string) error {
	return kernel.NewDomainError(domain.CodeLimitExceeded, message)
}

// isBinary reports a NUL in the first 8192 bytes or content that is not valid UTF-8.
func isBinary(b []byte) bool {
	head := b
	if len(head) > binarySniffBytes {
		head = head[:binarySniffBytes]
	}
	for _, c := range head {
		if c == 0 {
			return true
		}
	}
	return !utf8.Valid(b)
}

// BuildContent validates the files of a submission, hashes every blob itself (so a blob's key
// always equals the SHA-256 of its bytes), builds the manifest (which guarantees the kind's entry
// file is present) and parses the entry file's frontmatter. It returns the content and the blobs
// to store, keyed by hash.
func BuildContent(deps Deps, spec domain.KindSpec, files []FileInput, authorID string, message *string) (domain.Content, map[string][]byte, error) {
	if len(files) > maxFiles {
		return domain.Content{}, nil, limitExceeded(fmt.Sprintf("a %s may contain at most %d files", spec.Kind, maxFiles))
	}
	if !spec.ExtraFiles && len(files) > 1 {
		return domain.Content{}, nil, kernel.NewDomainError(domain.CodeInvalidPath, "only "+spec.EntryFile+" is allowed")
	}
	var total int
	entries := make([]domain.ManifestEntry, 0, len(files))
	blobs := make(map[string][]byte, len(files))
	var entryBytes []byte
	entryBinary := false
	for _, f := range files {
		path, err := domain.ParsePath(f.Path)
		if err != nil {
			return domain.Content{}, nil, err
		}
		size := len(f.Bytes)
		if size > maxFileBytes {
			return domain.Content{}, nil, limitExceeded(fmt.Sprintf("file %q exceeds %d bytes", path, maxFileBytes))
		}
		total += size
		if total > maxArtifactBytes {
			return domain.Content{}, nil, limitExceeded(fmt.Sprintf("%s exceeds %d bytes in total", spec.Kind, maxArtifactBytes))
		}
		hash := deps.Hasher.SHA256(f.Bytes)
		blobs[hash] = f.Bytes
		binary := isBinary(f.Bytes)
		entries = append(entries, domain.ManifestEntry{Path: path, SHA256: hash, Size: int64(size), Binary: binary})
		if path == spec.EntryFile {
			entryBytes, entryBinary = f.Bytes, binary
		}
	}
	manifest, err := domain.NewManifest(entries, spec.EntryFile)
	if err != nil {
		return domain.Content{}, nil, err
	}
	if entryBinary {
		return domain.Content{}, nil, kernel.NewDomainError(domain.CodeInvalidFrontmatter, spec.EntryFile+" must be UTF-8 text")
	}
	if spec.MaxEntryBytes > 0 && len(entryBytes) > spec.MaxEntryBytes {
		return domain.Content{}, nil, limitExceeded(fmt.Sprintf("%s exceeds %d bytes", spec.EntryFile, spec.MaxEntryBytes))
	}
	yamlText, _, err := domain.SplitFrontmatter(string(entryBytes), spec.EntryFile)
	if err != nil {
		return domain.Content{}, nil, err
	}
	data, err := deps.Decoder.Decode(yamlText)
	if err != nil {
		return domain.Content{}, nil, kernel.NewDomainError(domain.CodeInvalidFrontmatter,
			fmt.Sprintf("%s frontmatter is not valid YAML: %s", spec.EntryFile, err))
	}
	if data == nil {
		data = map[string]any{}
	}
	parsed, err := spec.Parse(data)
	if err != nil {
		return domain.Content{}, nil, err
	}
	return domain.Content{Parsed: parsed, Manifest: manifest, AuthorID: authorID, Message: message}, blobs, nil
}

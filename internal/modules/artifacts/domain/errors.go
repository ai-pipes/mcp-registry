package domain

import "github.com/ai-pipes/mcp-registry/internal/kernel"

// Error codes of the artifacts module (the TypeScript CatalogErrorCode of skills and subagents).
// The domain itself returns the invalid_* (but invalid_input), missing_entry_file, name_mismatch
// and duplicate_path codes; the others are used by the application layer.
const (
	CodeInvalidSlug        = "invalid_slug"
	CodeInvalidPath        = "invalid_path"
	CodeInvalidFrontmatter = "invalid_frontmatter"
	CodeMissingEntryFile   = "missing_entry_file"
	CodeNameMismatch       = "name_mismatch"
	CodeDuplicatePath      = "duplicate_path"
	CodeVersionConflict    = "version_conflict"
	CodeNotFound           = "not_found"
	CodeArchived           = "archived"
	CodeExists             = "exists"
	CodeLimitExceeded      = "limit_exceeded"
	CodeInvalidFolder      = "invalid_folder"
	CodeInvalidPolicy      = "invalid_policy"
	CodeInvalidSource      = "invalid_source"
	CodeNotImported        = "not_imported"
	CodeForbidden          = "forbidden"
	CodeNoPending          = "no_pending"
	CodeUnknownKind        = "unknown_kind"
	CodeInvalidInput       = "invalid_input"
	// CodeContentRefused is a version with a high finding of the content checks where
	// ARTIFACT_CONTENT_CHECKS is block.
	CodeContentRefused = "content_refused"
	// CodeInvalidImport is a history ImportArtifact or ImportFolder refuses (the migration from the
	// skills-registry server); it never reaches HTTP.
	CodeInvalidImport = "invalid_import"
	// CodeInvalidAccess is an access kernel.ParseAccess refuses, or one that names a person
	// identity does not know (the application's check).
	CodeInvalidAccess = "invalid_access"
)

// Codes lists every error code of the module, so that an interface can decide (and a test can pin)
// how each one is answered. TestCodesListsEveryCode keeps it in step with the constants above.
func Codes() []string {
	return []string{
		CodeInvalidSlug, CodeInvalidPath, CodeInvalidFrontmatter, CodeMissingEntryFile, CodeNameMismatch,
		CodeDuplicatePath, CodeVersionConflict, CodeNotFound, CodeArchived, CodeExists, CodeLimitExceeded,
		CodeInvalidFolder, CodeInvalidPolicy, CodeInvalidSource, CodeNotImported, CodeForbidden, CodeNoPending,
		CodeUnknownKind, CodeInvalidInput, CodeInvalidAccess, CodeInvalidImport,
		CodeContentRefused,
	}
}

// newError is the module's refusal: a kernel.DomainError (kernel.AsDomainError finds it).
func newError(code, message string) error { return kernel.NewDomainError(code, message) }

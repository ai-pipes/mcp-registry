package http

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The upload limits (plan 01): the use cases check them again on what they are given; here they
// stop a body before the rest of it is read.
const (
	maxUploadFiles     = 500
	maxUploadPartBytes = 1_048_576
)

// readUpload reads a multipart/form-data body as a stream. A part with a file name is a file whose
// path is its form name; a part without one is a text field, which must be one of textFields and
// may not repeat. More than maxUploadFiles file parts, or a part over maxUploadPartBytes, is
// limit_exceeded as soon as it is seen, before the rest is read. A body the body limit cut is the
// *http.MaxBytesError (WriteDomainError answers it 413); a body that is not multipart is
// invalid_request.
func readUpload(r *http.Request, textFields []string) (fields map[string]string, files []artifacts.FileInput, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, httpx.InvalidRequest("expected multipart/form-data")
	}
	fields = map[string]string{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return fields, files, nil
		}
		if err != nil {
			return nil, nil, bodyError(err)
		}
		name, isFile := part.FormName(), part.FileName() != ""
		if isFile && len(files) == maxUploadFiles {
			return nil, nil, limitExceeded(fmt.Sprintf("an artifact may contain at most %d files", maxUploadFiles))
		}
		if !isFile {
			if !slices.Contains(textFields, name) {
				return nil, nil, httpx.InvalidRequest(fmt.Sprintf("unknown field %q", name))
			}
			if _, seen := fields[name]; seen {
				return nil, nil, httpx.InvalidRequest(fmt.Sprintf("field %q is given twice", name))
			}
		}
		b, err := io.ReadAll(io.LimitReader(part, maxUploadPartBytes+1))
		if err != nil {
			return nil, nil, bodyError(err)
		}
		if len(b) > maxUploadPartBytes {
			what := "field"
			if isFile {
				what = "file"
			}
			return nil, nil, limitExceeded(fmt.Sprintf("%s %q exceeds %d bytes", what, name, maxUploadPartBytes))
		}
		if isFile {
			files = append(files, artifacts.FileInput{Path: name, Bytes: b})
		} else {
			fields[name] = string(b)
		}
	}
}

// bodyError is a failed read of the body: the body limit's cut as it is (a 413), anything else a
// malformed body.
func bodyError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	return httpx.InvalidRequest("body is not valid multipart/form-data")
}

func limitExceeded(message string) error {
	return kernel.NewDomainError(artifacts.CodeLimitExceeded, message)
}

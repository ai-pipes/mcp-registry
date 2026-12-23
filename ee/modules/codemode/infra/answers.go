// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"encoding/json"
	"errors"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
)

// answers is the app.AnswerDecoder over an AnswerValidator.
type answers struct{ v *AnswerValidator }

// NewAnswers makes v the app.AnswerDecoder: ErrAnswerTooLarge and Violation become app's.
func NewAnswers(v *AnswerValidator) app.AnswerDecoder { return answers{v: v} }

func (a answers) Decode(decode string, output []byte, content, structured json.RawMessage, maxBytes int) (json.RawMessage, error) {
	val, err := a.v.Decode(decode, output, content, structured, maxBytes)
	if err == nil {
		return val, nil
	}
	var viol Violation
	switch {
	case errors.Is(err, ErrAnswerTooLarge):
		return nil, app.ErrAnswerTooLarge
	case errors.As(err, &viol):
		return nil, &app.AnswerViolation{Pointer: viol.Pointer, Expected: viol.Expected}
	}
	return nil, err
}

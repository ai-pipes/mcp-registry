// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

func TestMaxAnswerBytesIsTheDomainLimit(t *testing.T) {
	if MaxAnswerBytes != domain.AnswerBytesCeiling {
		t.Fatalf("%d != %d", MaxAnswerBytes, domain.AnswerBytesCeiling)
	}
}

func TestAnswersDecodeAValidAnswer(t *testing.T) {
	d := NewAnswers(NewAnswerValidator())
	got, err := d.Decode("structured", []byte(itemsSchema), nil, []byte(`[{"id":1,"state":"open"}]`), MaxAnswerBytes)
	if err != nil || string(got) != `[{"id":1,"state":"open"}]` {
		t.Fatalf("%s, %v", got, err)
	}
}

func TestAnswersMapATooLargeAnswer(t *testing.T) {
	d := NewAnswers(NewAnswerValidator())
	_, err := d.Decode("structured", []byte(itemsSchema), nil, []byte(`"`+strings.Repeat("a", MaxAnswerBytes)+`"`), MaxAnswerBytes)
	if !errors.Is(err, app.ErrAnswerTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestAnswersMapAViolation(t *testing.T) {
	d := NewAnswers(NewAnswerValidator())
	_, err := d.Decode("structured", []byte(itemsSchema), nil, []byte(`{"a":1}`), MaxAnswerBytes)
	var v *app.AnswerViolation
	if !errors.As(err, &v) {
		t.Fatalf("got %v", err)
	}
	if v.Pointer != "" || v.Expected != "array" {
		t.Errorf("%+v", v)
	}
	_, err = d.Decode("structured", []byte(itemsSchema), nil, []byte(`[{"id":"x","state":"open"}]`), MaxAnswerBytes)
	if !errors.As(err, &v) || v.Pointer != "/0/id" {
		t.Errorf("got %v", err)
	}
}

func TestAnswersPassOtherErrorsOn(t *testing.T) {
	d := NewAnswers(NewAnswerValidator())
	_, err := d.Decode("bogus", []byte(itemsSchema), nil, nil, MaxAnswerBytes)
	var v *app.AnswerViolation
	if err == nil || errors.As(err, &v) || errors.Is(err, app.ErrAnswerTooLarge) {
		t.Fatalf("got %v", err)
	}
}

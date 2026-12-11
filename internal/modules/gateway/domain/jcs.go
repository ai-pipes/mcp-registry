package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"unicode/utf16"
)

// ErrNotCanonicalizable covers: a JSON text CanonicalJSON cannot write: invalid JSON, or a number
// outside the range of an IEEE 754 double.
var ErrNotCanonicalizable = errors.New("json cannot be canonicalized")

// CanonicalJSON is the JSON Canonicalization Scheme (RFC 8785) of a JSON text: no whitespace,
// object members sorted by the UTF-16 code units of their names, numbers written as ECMAScript
// writes a double, strings escaping only the quote, the backslash and the control characters.
// With duplicate member names the last wins (as the gateway reads every key).
func CanonicalJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, ErrNotCanonicalizable
	}
	if _, err := dec.Token(); err == nil {
		return nil, ErrNotCanonicalizable // more than one value
	}
	var b bytes.Buffer
	if err := writeCanonical(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeCanonical(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil || math.IsInf(f, 0) {
			return ErrNotCanonicalizable
		}
		writeES6Number(b, f)
	case string:
		writeCanonicalString(b, x)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonical(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareUTF16)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalString(b, k)
			b.WriteByte(':')
			if err := writeCanonical(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return ErrNotCanonicalizable
	}
	return nil
}

// writeES6Number writes a finite double as ECMAScript's Number.prototype.toString does, which is
// what encoding/json does for a float64, except that negative zero is written 0.
func writeES6Number(b *bytes.Buffer, f float64) {
	if f == 0 {
		b.WriteByte('0')
		return
	}
	out, _ := json.Marshal(f) // a finite float64 always encodes
	b.Write(out)
}

func writeCanonicalString(b *bytes.Buffer, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[r>>4])
				b.WriteByte(hex[r&0xf])
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

func compareUTF16(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

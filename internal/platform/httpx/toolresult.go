package httpx

import (
	"bytes"
	"encoding/json"
)

// The rendering of MCP tool results as the reference's JavaScript writes them (JSON.stringify):
// shared by every module that answers on /mcp.

// MarshalJS is JSON.stringify of v for the values the MCP answers carry: compact, `<`, `>` and `&`
// not escaped, U+2028 and U+2029 written raw (encoding/json escapes both even without HTML
// escaping). A json.RawMessage inside v is compacted and kept otherwise.
func MarshalJS(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return RawLineSeparators(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// RawLineSeparators replaces the escapes \u2028 and \u2029 in a JSON text by the characters
// themselves, which is the same JSON value written as JavaScript writes it. Backslashes come in
// escape pairs inside strings (and nowhere else in JSON), so an escaped backslash followed by
// "u2028" is left alone.
func RawLineSeparators(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if b[i+1] == 'u' && i+5 < len(b) && b[i+2] == '2' && b[i+3] == '0' && b[i+4] == '2' && (b[i+5] == '8' || b[i+5] == '9') {
			if b[i+5] == '8' {
				out = append(out, "\u2028"...)
			} else {
				out = append(out, "\u2029"...)
			}
			i += 5
			continue
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}

// Structured is the result of a tool that answers a value: one text block holding the compact
// JSON of value, and structuredContent, the same value.
func Structured(value any) ([]byte, error) {
	js, err := MarshalJS(value)
	if err != nil {
		return nil, err
	}
	text, err := MarshalJS(string(js))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(`{"content":[{"type":"text","text":`)
	b.Write(text)
	b.WriteString(`}],"structuredContent":`)
	b.Write(js)
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Failure is an agent-facing failure: an isError result with exactly one text block.
func Failure(text string) []byte {
	block, _ := MarshalJS(struct { // a struct of strings always encodes
		Type string `json:"type"`
		Text string `json:"text"`
	}{"text", text})
	return []byte(`{"content":[` + string(block) + `],"isError":true}`)
}

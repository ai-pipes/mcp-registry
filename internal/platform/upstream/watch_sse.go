package upstream

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// watchEventMax bounds one event of a change stream (design Part H): its data, and any single
// line. An open stream has no other bound (no deadline, no total budget), so keep-alive comments
// and ignored events never add up to anything.
const watchEventMax = 64 << 10

// errEventTooLarge is an event or a line over watchEventMax: the stream is dropped (too_large).
// maxLineOverhead is what a line may carry beyond an event's data: "data: " and the line ending.
const maxLineOverhead = 16

var errEventTooLarge = errors.New("upstream stream event too large")

// sseReader reads Server-Sent Events: the data lines of each event joined by "\n"; comments and
// the fields id, retry and event are ignored (the gateway never resumes a stream), an event that
// the end of the stream cuts is dropped.
type sseReader struct {
	r *bufio.Reader
}

func newSSEReader(r io.Reader) *sseReader { return &sseReader{r: bufio.NewReaderSize(r, 4096)} }

// next returns the data of the next event; io.EOF at the end of the stream.
func (s *sseReader) next() ([]byte, error) {
	var data []byte
	has := false
	for {
		line, err := s.line()
		if err != nil {
			return nil, err
		}
		if len(line) == 0 {
			if has {
				return data, nil
			}
			continue
		}
		if line[0] == ':' {
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		if string(field) != "data" {
			continue
		}
		value = bytes.TrimPrefix(value, []byte(" "))
		if has {
			data = append(data, '\n')
		}
		if len(data)+len(value) > watchEventMax {
			return nil, errEventTooLarge
		}
		data, has = append(data, value...), true
	}
}

// line reads one line without its ending (LF or CRLF): at most watchEventMax bytes plus room for
// a field name (maxLineOverhead).
func (s *sseReader) line() ([]byte, error) {
	var line []byte
	for {
		part, err := s.r.ReadSlice('\n')
		if len(line)+len(part) > watchEventMax+maxLineOverhead {
			return nil, errEventTooLarge
		}
		line = append(line, part...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err // io.EOF included: a last line without its ending is dropped
	}
	line = bytes.TrimSuffix(line, []byte("\n"))
	return bytes.TrimSuffix(line, []byte("\r")), nil
}

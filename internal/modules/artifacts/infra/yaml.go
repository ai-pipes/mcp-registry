package infra

import (
	"errors"
	"fmt"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// maxYAMLNodes bounds the nodes visited while decoding, aliases followed included, so a document
// of nested aliases (billion laughs) is refused instead of expanded.
const maxYAMLNodes = 10_000

// maxYAMLBytes bounds the text of the decoded keys and values, aliases written out: a long string
// repeated by aliases is few nodes but a lot of text. No file within the upload limit (1 MiB)
// reaches it without aliases.
const maxYAMLBytes = 4 << 20

// budget is what is left of both limits while a document is decoded.
type budget struct{ nodes, bytes int }

// spend takes one node with its text off the budget.
func (b *budget) spend(n *yaml.Node) error {
	if b.nodes--; b.nodes < 0 {
		return lineError(n, "too many nodes")
	}
	if n.Kind == yaml.ScalarNode {
		if b.bytes -= len(n.Value); b.bytes < 0 {
			return lineError(n, "too much text")
		}
	}
	return nil
}

var libraryLine = regexp.MustCompile(`line (\d+)`)

// YAMLDecoder implements app.FrontmatterDecoder. It decodes through yaml.Node: timestamps stay
// verbatim text, duplicate keys are refused, and every error is reduced to a line number (and a
// fixed phrase), never to the text of the document.
type YAMLDecoder struct{}

// Decode decodes the YAML text of a frontmatter block into a mapping. Blank text, or text of
// comments only, gives nil, nil.
func (YAMLDecoder) Decode(text string) (map[string]any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, libraryError(err)
	}
	if doc.Kind == 0 {
		return nil, nil
	}
	root := &doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, nil
		}
		root = root.Content[0]
	}
	v, err := convert(root, &budget{nodes: maxYAMLNodes, bytes: maxYAMLBytes})
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, lineError(root, "frontmatter must be a mapping")
	}
	return m, nil
}

// libraryError keeps only the line of a library error.
func libraryError(err error) error {
	if m := libraryLine.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("line %s", m[1])
	}
	return errors.New("syntax error")
}

func lineError(n *yaml.Node, msg string) error {
	return fmt.Errorf("line %d: %s", n.Line, msg)
}

func convert(n *yaml.Node, left *budget) (any, error) {
	if err := left.spend(n); err != nil {
		return nil, err
	}
	switch n.Kind {
	case yaml.AliasNode:
		return convert(n.Alias, left)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := convert(c, left)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		return convertMapping(n, left)
	case yaml.ScalarNode:
		return convertScalar(n)
	default:
		return nil, lineError(n, "unsupported node")
	}
}

func convertMapping(n *yaml.Node, left *budget) (any, error) {
	out := make(map[string]any, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		for key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if err := left.spend(key); err != nil {
			return nil, err
		}
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
			return nil, lineError(n.Content[i], "keys must be strings")
		}
		if _, dup := out[key.Value]; dup {
			return nil, lineError(n.Content[i], "duplicate key")
		}
		v, err := convert(n.Content[i+1], left)
		if err != nil {
			return nil, err
		}
		out[key.Value] = v
	}
	return out, nil
}

func convertScalar(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!bool":
		return decodeScalar[bool](n)
	case "!!int":
		return decodeScalar[int](n)
	case "!!float":
		return decodeScalar[float64](n)
	default: // !!str, !!timestamp, !!binary and custom tags stay verbatim text
		return n.Value, nil
	}
}

// decodeScalar decodes a scalar into T; the library's message is dropped.
func decodeScalar[T any](n *yaml.Node) (any, error) {
	var v T
	if err := n.Decode(&v); err != nil {
		return nil, lineError(n, "invalid value")
	}
	return v, nil
}

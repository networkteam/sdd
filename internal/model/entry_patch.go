package model

import (
	"bytes"
	"fmt"
	"slices"
)

// entryIndent is the indent FormatFrontmatter writes with (yaml.Marshal's).
const entryIndent = 4

// SetEntryField sets the top-level frontmatter scalar key in an entry file's
// content to value. Unlike rewriting the file with FormatFrontmatter, keys
// this version does not know, a procedure spec that does not decode, and
// comments survive; the body is kept byte for byte.
func SetEntryField(content []byte, key string, value any) ([]byte, error) {
	const open = "---\n"
	if !bytes.HasPrefix(content, []byte(open)) {
		return nil, fmt.Errorf("missing frontmatter delimiter")
	}
	frontmatter, body, found := bytes.Cut(content[len(open):], []byte("\n---\n"))
	if !found {
		return nil, fmt.Errorf("missing closing frontmatter delimiter")
	}
	patched, err := patchYAML(slices.Concat(frontmatter, []byte("\n")), key, entryIndent, setScalar(key, value))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(open)+len(patched)+len(open)+len(body))
	out = append(out, open...)
	out = append(out, patched...)
	out = append(out, open...)
	return append(out, body...), nil
}

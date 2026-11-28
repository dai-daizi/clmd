package exclude

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	beginMarker = "# >>> clmd managed >>>"
	endMarker   = "# <<< clmd managed <<<"
)

// Read returns the repo-relative paths listed in the managed block of the
// exclude file at path. A missing file or block means no paths.
func Read(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, block, _ := splitBlock(string(data))
	var paths []string
	for _, line := range block {
		if line == "" {
			continue
		}
		paths = append(paths, unescape(strings.TrimPrefix(line, "/")))
	}
	return paths, nil
}

// Write replaces the managed block with one root-anchored line per path,
// leaving every line outside the block as it was. No paths removes the block.
func Write(path string, paths []string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	before, _, after := splitBlock(string(data))

	lines := append([]string{}, before...)
	if len(paths) > 0 {
		lines = append(lines, beginMarker)
		for _, p := range paths {
			lines = append(lines, "/"+escape(filepath.ToSlash(p)))
		}
		lines = append(lines, endMarker)
	}
	lines = append(lines, after...)

	out := strings.Join(lines, "\n")
	if out != "" {
		out += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

// splitBlock returns the lines before, inside and after the managed block.
// Without a complete block, everything counts as "before".
func splitBlock(content string) (before, block, after []string) {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	if content == "" {
		lines = nil
	}
	begin, end := -1, -1
	for i, l := range lines {
		if l == beginMarker && begin == -1 {
			begin = i
		} else if l == endMarker && begin != -1 {
			end = i
			break
		}
	}
	if begin == -1 || end == -1 {
		return lines, nil, nil
	}
	return lines[:begin], lines[begin+1 : end], lines[end+1:]
}

// gitignore treats these specially inside a pattern; see gitignore(5).
const special = `\*?[`

func escape(p string) string {
	var b strings.Builder
	for _, r := range p {
		if strings.ContainsRune(special, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	s := b.String()
	// Trailing spaces are dropped unless escaped.
	trimmed := strings.TrimRight(s, " ")
	return trimmed + strings.Repeat(`\ `, len(s)-len(trimmed))
}

func unescape(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+1 < len(p) {
			i++
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

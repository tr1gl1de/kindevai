package domain

import (
	"fmt"
	"slices"
	"strings"
)

// CodexConfigWithoutProjects returns a Codex config.toml without its `projects` table (KIN-426): every `[projects…]`
// and `[[projects…]]` table with its keys and every top-level `projects…` key is dropped, everything else is kept as
// written (a comment inside a dropped table goes with it). Codex trusts a project — and then loads its .codex/config.toml and .codex/rules — only through that table,
// so a config without it trusts no repository. A file the parser cannot read is an error: it is never passed on
// unfiltered.
func CodexConfigWithoutProjects(data []byte) ([]byte, error) {
	p := &tomlParser{s: string(data), line: 1, defined: map[string]bool{}, set: func([]string, tomlValue) {}}
	var out strings.Builder
	dropping, kept := false, 0
	for {
		p.skipBlank()
		if p.eof() {
			break
		}
		// What lies between statements (blank lines, comments) is kept unless it is inside a dropped table.
		if !dropping {
			out.WriteString(p.s[kept:p.i])
		}
		start := p.i
		drop := dropping
		if p.peek() == '[' {
			if err := p.header(); err != nil {
				return nil, fmt.Errorf("line %d: %w", p.line, err)
			}
			dropping = p.table[0] == "projects"
			drop = dropping
		} else {
			key, err := p.key()
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", p.line, err)
			}
			full := append(slices.Clone(p.table), key...)
			if err := p.keyValue(full, 0); err != nil {
				return nil, fmt.Errorf("line %d: %w", p.line, err)
			}
			if err := p.endLine(); err != nil {
				return nil, fmt.Errorf("line %d: %w", p.line, err)
			}
			drop = drop || len(p.table) == 0 && key[0] == "projects"
		}
		if !drop {
			out.WriteString(p.s[start:p.i])
		}
		kept = p.i
	}
	if !dropping {
		out.WriteString(p.s[kept:])
	}
	return []byte(out.String()), nil
}

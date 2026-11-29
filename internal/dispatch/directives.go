package dispatch

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
)

// scanDirectives consumes the source once, including generated literals and
// comments of arbitrary length. Only an actual line directive needs storage.
func scanDirectives(src io.Reader, visit func(string) error) (int64, error) {
	r := bufio.NewReaderSize(src, 32<<10)
	var size int64
	var quote byte // '"', '\'', or the raw-string delimiter
	var lineComment, blockComment, escaped, capture bool
	var directive strings.Builder
	start := true
	finish := func() error {
		if !capture {
			return nil
		}
		capture = false
		s := directive.String()
		directive.Reset()
		return visit(strings.TrimSuffix(s, "\r"))
	}
	for {
		c, err := r.ReadByte()
		if err == io.EOF {
			if lineComment {
				err = finish()
			} else {
				err = nil
			}
			return size, err
		}
		if err != nil {
			return size, err
		}
		size++
		atStart := start
		start = c == '\n'
		switch {
		case lineComment, blockComment:
			if lineComment && start {
				lineComment = false
				if err := finish(); err != nil {
					return size, err
				}
				continue
			}
			if blockComment && c == '*' {
				next, _ := r.Peek(1)
				if len(next) != 0 && next[0] == '/' {
					r.Discard(1)
					size++
					blockComment = false
					if err := finish(); err != nil {
						return size, err
					}
					continue
				}
			}
			if capture {
				if directive.Len() >= 64<<10 {
					return size, fmt.Errorf("line directive too long")
				}
				directive.WriteByte(c)
			}
		case quote != 0:
			if escaped {
				escaped = false
			} else if c == quote || (start && quote != '`') {
				quote = 0
			} else if c == '\\' && quote != '`' {
				escaped = true
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '/':
			next, _ := r.Peek(6)
			if len(next) == 0 {
				continue
			}
			lineComment, blockComment = next[0] == '/', next[0] == '*'
			if !lineComment && !blockComment {
				continue
			}
			n := 1
			if (blockComment || atStart) && bytes.HasPrefix(next[1:], []byte("line ")) {
				n += len("line ")
				capture = true
			}
			r.Discard(n)
			size += int64(n)
		}
	}
}

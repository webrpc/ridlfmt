package formatter

import (
	"fmt"
	"strconv"
	"strings"
)

// quotedEnd returns the index after the closing quote. Keep the source bytes:
// rewriting escapes or whitespace inside a RIDL literal can change its value.
func quotedEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return 0
}

func literalEnd(s string) int {
	if strings.HasPrefix(s, `"`) {
		return quotedEnd(s)
	}
	if i := strings.IndexAny(s, " \t\r"); i >= 0 {
		return i
	}
	return len(s)
}

// splitInlineMeta recognizes a '+' token, not a plus inside a word, a string,
// or a comment. The caller knows whether the current declaration accepts it.
func splitInlineMeta(s string) (string, string) {
	inWord := false
	for i := 0; i < len(s); i++ {
		c := rune(s[i])
		if c == '"' {
			end := quotedEnd(s[i:])
			if end == 0 {
				break
			}
			i += end - 1
			inWord = false
			continue
		}
		if isWordBreak(c) {
			inWord = false
		} else if !inWord {
			switch c {
			case '+':
				return strings.TrimSpace(s[:i]), s[i:]
			case '#':
				return s, ""
			default:
				inWord = isWordBeginning(c)
			}
		}
	}
	return s, ""
}

func appendMetadata(owner, meta string) string {
	if meta != "" {
		return owner + " " + formatMetadata(meta)
	}
	return owner
}

// formatMetadata consumes the value before looking for comments. Unlike an
// annotation value, a bare tag value includes every non-whitespace byte,
// including '#' and '='. Keep same-line tags on their owner's line so any
// inline documentation remains attached to the same declaration.
func formatMetadata(s string) string {
	var out strings.Builder
	for strings.HasPrefix(s, "+") {
		key, rest, ok := strings.Cut(s[1:], "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t\r#") {
			break
		}
		value := strings.TrimLeft(rest, " \t\r")
		end := literalEnd(value)
		if end == 0 {
			break
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString("+ ")
		out.WriteString(key)
		out.WriteString(" = ")
		out.WriteString(value[:end])
		s = strings.TrimSpace(value[end:])
	}
	if s != "" {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		if c := parseComment(s); strings.HasPrefix(s, "#") && c != nil {
			out.WriteString(c.getString())
		} else {
			out.WriteString(s)
		}
	}
	return out.String()
}

func parseErrorLine(line string) (ridlError, error) {
	s, c := parseAndDivideInlineComment(line)
	s = strings.TrimSpace(strings.TrimPrefix(s, "error"))
	codeEnd := literalEnd(s)
	code, err := strconv.Atoi(s[:codeEnd])
	if err != nil {
		return ridlError{}, fmt.Errorf("strconv error code: %w", err)
	}
	s = strings.TrimSpace(s[codeEnd:])
	nameEnd := literalEnd(s)
	name := s[:nameEnd]
	s = strings.TrimSpace(s[nameEnd:])
	end := literalEnd(s)
	if name == "" || end == 0 {
		return ridlError{}, fmt.Errorf("wrong error format line=(%s)", line)
	}
	message := s[:end]
	bare := message[0] != '"'
	if !bare {
		message = message[1 : len(message)-1]
	}
	e := ridlError{code: code, name: name, description: message, bareMessage: bare, inlineComment: c}
	if fields := strings.Fields(s[end:]); len(fields) > 0 {
		if len(fields) != 2 || fields[0] != "HTTP" {
			return ridlError{}, fmt.Errorf("wrong format of end of an error =(%s)", s[end:])
		}
		e.httpCode, err = strconv.Atoi(fields[1])
		if err != nil {
			return ridlError{}, fmt.Errorf("strconv http code: %w", err)
		}
		e.hasHTTP = true
	}
	return e, nil
}

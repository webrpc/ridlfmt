package formatter

import (
	"fmt"
	"strings"
)

// formatMethodSignature formats a service method without its comments or options.
func formatMethodSignature(signature string) (string, error) {
	p := methodSignatureParser{rest: signature}
	if strings.ContainsAny(signature, "\x00\n") || !p.take("-") {
		return "", fmt.Errorf("expected a dash-prefixed method declaration")
	}
	p.space()
	name := p.word()
	if name == "" {
		return "", p.expected("a method name")
	}
	p.space()
	if name == "proxy" {
		target := p.word()
		if target == "" {
			return "", p.expected("a proxy target")
		}
		p.space()
		if p.rest != "" {
			return "", fmt.Errorf("unexpected method suffix: %s", p.rest)
		}
		return "- proxy " + target, nil
	}

	p.out.Grow(len(signature))
	p.out.WriteString("- ")
	stream := name == "stream"
	if stream {
		name = p.word()
		if name == "" {
			return "", p.expected("a method name after stream")
		}
		p.space()
		p.out.WriteString("stream ")
	}
	nameStart := p.out.Len()
	p.out.WriteString(name)
	// Older ridlfmt releases also repaired whitespace inside a method name.
	// Keep that repair here, but never join words in the argument lists.
	for part := p.word(); part != ""; part = p.word() {
		p.out.WriteString(part)
		p.space()
	}
	if joined := p.out.String()[nameStart:]; !stream && (joined == "stream" || joined == "proxy") {
		return "", fmt.Errorf("expected a method name, got %q", joined)
	}
	if err := p.arguments(); err != nil {
		return "", fmt.Errorf("method inputs: %w", err)
	}
	p.space()
	if p.take("=>") {
		p.out.WriteString(" => ")
		p.space()
		if word := p.word(); word != "" {
			if word != "stream" {
				return "", fmt.Errorf("expected '(' or stream after '=>', got %q", word)
			}
			p.out.WriteString("stream ")
			p.space()
		}
		if err := p.arguments(); err != nil {
			return "", fmt.Errorf("method outputs: %w", err)
		}
		p.space()
	}
	if p.rest != "" {
		return "", fmt.Errorf("unexpected method suffix: %s", p.rest)
	}
	return p.out.String(), nil
}

type methodSignatureParser struct {
	rest string
	out  strings.Builder
}

func (p *methodSignatureParser) take(prefix string) bool {
	rest, ok := strings.CutPrefix(p.rest, prefix)
	p.rest = rest
	return ok
}

func (p *methodSignatureParser) space() bool {
	rest := strings.TrimLeft(p.rest, " \t\r")
	spaced := len(rest) != len(p.rest)
	p.rest = rest
	return spaced
}

func methodWordStart(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || b == '_'
}

func (p *methodSignatureParser) word() string {
	if p.rest == "" || !methodWordStart(p.rest[0]) {
		return ""
	}
	// Match RIDL's lexer: '|' starts a bar token, but does not break a word.
	end := strings.IndexAny(p.rest, " \t\r[]()<>{}=:¿?¡!,\"")
	if end < 0 {
		end = len(p.rest)
	}
	word := p.rest[:end]
	p.rest = p.rest[end:]
	return word
}

func (p *methodSignatureParser) expected(what string) error {
	if p.rest == "" {
		return fmt.Errorf("expected %s, got end of signature", what)
	}
	return fmt.Errorf("expected %s near %q", what, p.rest)
}

func (p *methodSignatureParser) arguments() error {
	if !p.take("(") {
		return p.expected("'('")
	}
	p.out.WriteByte('(')
	haveArgument := false
	for {
		p.space()
		if p.take(")") {
			p.out.WriteByte(')')
			return nil
		}
		if p.take(",") || p.take("|") {
			continue
		}
		name := p.word()
		if name == "" {
			return p.expected("an argument or ')'")
		}
		p.space()
		if !haveArgument && p.take(")") {
			// The succinct form is one bare type token, not a named argument.
			p.out.WriteString(name)
			p.out.WriteByte(')')
			return nil
		}
		optional := p.take("?")
		if optional {
			p.space()
		}
		if !p.take(":") {
			return p.expected("':' after the argument name")
		}
		if haveArgument {
			p.out.WriteString(", ")
		}
		p.out.WriteString(name)
		if optional {
			p.out.WriteByte('?')
		}
		p.out.WriteString(": ")
		p.space()
		if err := p.argumentType(); err != nil {
			return err
		}
		if !p.space() && p.rest != "" && !strings.ContainsRune(",|)", rune(p.rest[0])) {
			return p.expected("an argument separator or ')'")
		}
		haveArgument = true
	}
}

func (p *methodSignatureParser) argumentType() error {
	// Each opening map contributes a key and a comma before its value type.
	// Count pending closing brackets so even deeply nested maps need no recursion.
	depth := 0
	for {
		for p.take("[") {
			p.space()
			if !p.take("]") {
				return p.expected("']' in the list type")
			}
			p.out.WriteString("[]")
			p.space()
		}
		name := p.word()
		switch name {
		case "", "struct", "stream":
			return p.expected("an argument type")
		case "map":
			p.space()
			if !p.take("<") {
				return p.expected("'<' after map")
			}
			p.space()
			key := p.word()
			if key == "" {
				return p.expected("a map key type")
			}
			p.space()
			if !p.take(",") {
				return p.expected("',' after the map key type")
			}
			p.out.WriteString("map<")
			p.out.WriteString(key)
			p.out.WriteByte(',')
			p.space()
			depth++
			continue
		default:
			p.out.WriteString(name)
		}
		break
	}
	for range depth {
		p.space()
		if !p.take(">") {
			return p.expected("'>' after the map value type")
		}
		p.out.WriteByte('>')
	}
	return nil
}

package formatter

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type form struct {
	padding            int
	comments           []*comment
	errors             ridlErrors
	sortErrors         bool
	section            section
	topLvlSection      section
	pending            []pendingAnnotation
	annotationComments []*comment
	// trailer holds comment and blank lines seen after a stashed annotation;
	// they are written out where the annotation block lands.
	trailer []string
}

// pendingAnnotation keeps both spellings until we find the owning method.
type pendingAnnotation struct {
	old     string
	before  []string
	lines   []string
	success string
}

func newPendingAnnotation(tokens []string, c *comment, padding int) pendingAnnotation {
	indent := strings.Repeat(" ", padding)

	p := pendingAnnotation{old: c.appendInlineComment(indent + strings.Join(tokens, " "))}
	for i, t := range tokens {
		// The source line's inline comment belongs to its last annotation.
		var inline *comment
		if i == len(tokens)-1 {
			inline = c
		}
		// Keep @success above the signature until orderMethodBlocks can
		// check whether the formatted method can declare + success.
		if name, _, _ := strings.Cut(t, ":"); name == "@success" {
			p.success = inline.appendInlineComment(indent + t)
			continue
		}
		p.lines = append(p.lines, inline.appendInlineComment(indent+"+ "+formatAnnotationToken(t)))
	}

	return p
}

func (f *form) processLines(inputFile io.Reader) (string, error) {
	scanner := bufio.NewScanner(inputFile)

	var output strings.Builder
	var line string
	var prevSec section
	var err error

	for scanner.Scan() {
		line, err = f.formatLine(scanner.Text())
		if err != nil {
			return "", fmt.Errorf("format: %w", err)
		}

		if f.section == sectionUnknown {
			return "", fmt.Errorf("unknown section")
		}

		// Keep comments and blank lines interleaved with a pending annotation block.
		if len(f.pending) > 0 && f.section == sectionComment {
			f.holdComments()
		}

		if f.section == sectionEmpty {
			if len(f.pending) > 0 {
				f.holdBlank()
				prevSec = f.section

				continue
			}

			output.WriteString(f.commentsPrint())
			if prevSec == sectionError {
				output.WriteString(f.errorsPrint() + "\n")
			}

			output.WriteString(line + "\n")
			prevSec = f.section

			continue
		}

		if f.section == sectionError && prevSec != sectionError {
			output.WriteString(f.commentsPrint())
			output.WriteString(f.pendingPrint())
		}

		if prevSec == sectionError && f.section != sectionError {
			output.WriteString(f.errorsPrint() + "\n")
			output.WriteString(f.commentsPrint())
			output.WriteString(f.pendingPrint())
		}

		// Annotations below a method line are written as-is; above-method ones
		// under a service are stashed until we see the method they belong to.
		stashed := f.section == sectionAnnotation && f.topLvlSection == sectionService
		if !stashed && f.section != sectionComment && f.section != sectionError {
			output.WriteString(f.commentsPrint())
			output.WriteString(f.pendingPrint())
			output.WriteString(line + "\n")
		}

		prevSec = f.section
	}

	// The blank line after the error block separates it from whatever follows.
	errors := f.errorsPrint()
	if errors != "" {
		errors += "\n"
	}

	output.WriteString(f.pendingPrint())
	output.WriteString(errors)
	output.WriteString(f.commentsPrint())

	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading input file: %w", err)
	}

	return output.String(), nil
}

func (f *form) formatLine(line string) (string, error) {
	var prefix string
	line = strings.TrimSpace(line)

	if line == "" {
		f.section = sectionEmpty
		return line, nil
	}

	f.parseSection(line)

	switch f.section {
	case sectionWebRPC, sectionName, sectionVersion, sectionBasepath, sectionPathcase:
		f.padding = 0
		s, c := parseAndDivideInlineComment(line)
		key, value, ok := strings.Cut(s, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || (!strings.HasPrefix(value, `"`) && strings.Contains(value, "=")) {
			return "", fmt.Errorf("unexpected header assignment: %s", line)
		}
		if len(strings.Fields(key)) != 1 {
			return "", fmt.Errorf("unexpected header key %q: %s", key, line)
		}
		line = c.appendInlineComment(key + " = " + value)

	case sectionComment:
		f.comments = append(f.comments, parseComment(line))
	case sectionTypeAlias:
		s, meta := splitInlineMeta(line)
		s, c := parseAndDivideInlineComment(s)
		name, typ, ok := strings.Cut(strings.TrimPrefix(s, "type"), ":")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(typ) == "" {
			return "", fmt.Errorf("wrong type alias format: %s", line)
		}
		f.padding = 0
		line = c.appendInlineComment(appendMetadata("type "+strings.TrimSpace(name)+": "+removeSpaces(typ), meta))
	case sectionEnum:
		f.padding = 0
		s, c := parseAndDivideInlineComment(line)
		if name, typ, ok := strings.Cut(s, ":"); ok {
			s = reduceSpacesInString(name) + ": " + strings.TrimSpace(typ)
		} else {
			s = reduceSpacesInString(s)
		}
		line = c.appendInlineComment(s)
	case sectionStruct:
		f.padding = 0
		line = reduceSpaces(line)
	case sectionService, sectionImport:
		f.padding = 0
		s, c := parseAndDivideInlineComment(line)
		if end := strings.IndexFunc(s, unicode.IsSpace); end >= 0 {
			s = s[:end] + " " + strings.TrimSpace(s[end:])
		}
		line = c.appendInlineComment(s)
	case sectionError:
		f.padding = 0
		e, err := parseErrorLine(line)
		if err != nil {
			return "", err
		}
		f.errors = append(f.errors, e)
	case sectionField:
		f.padding = 2
		indent := strings.Repeat(" ", f.padding)
		switch f.topLvlSection {
		case sectionEnum, sectionStruct:
			s, meta := splitInlineMeta(line)
			s, c := parseAndDivideInlineComment(s)
			body := strings.TrimSpace(strings.TrimPrefix(s, "-"))
			if f.topLvlSection == sectionEnum {
				if name, value, ok := strings.Cut(body, "="); ok {
					body = strings.TrimSpace(name) + " = " + strings.TrimSpace(value)
				}
			} else {
				name, typ, ok := strings.Cut(body, ":")
				if !ok {
					return "", fmt.Errorf("wrong struct field format: %s", line)
				}
				body = strings.TrimSpace(name) + ": " + reduceSpacesInString(typ)
			}
			line = c.appendInlineComment(appendMetadata(indent+"- "+body, meta))
		case sectionService:
			s, c := parseAndDivideInlineComment(line)
			s, meta := splitInlineMeta(s)
			s, methodErrors, err := splitMethodErrors(s)
			if err != nil {
				return "", err
			}
			method, err := formatMethodSignature(s)
			if err != nil {
				return "", err
			}
			if meta != "" && isMethodAnnotationLine(meta) {
				line = indent + method + "\n" + c.appendInlineComment(formatMethodAnnotation(meta, 4))
			} else {
				line = c.appendInlineComment(indent + method)
				if meta != "" {
					line += "\n" + formatServiceMeta(meta, 4)
				}
			}
			if len(f.pending) > 0 {
				var annotations []string
				prefix, annotations = f.migratePending()
				if len(annotations) > 0 {
					line += "\n" + strings.Join(annotations, "\n")
				}
			}
			if methodErrors != "" {
				line += "\n" + formatMethodOption("error", methodErrors, 4)
			}
		case sectionImport:
			s, c := parseAndDivideInlineComment(line)
			body := strings.TrimSpace(strings.TrimPrefix(s, "-"))
			if !strings.HasPrefix(body, `"`) {
				if file, member, ok := strings.Cut(body, ":"); ok {
					body = strings.TrimSpace(file) + ": " + strings.TrimSpace(member)
				}
			}
			line = c.appendInlineComment(indent + "- " + body)
		default:
			return "", fmt.Errorf("wrong top level for field %s", line)
		}
	case sectionTag:
		f.padding = 4
		line = strings.Repeat(" ", f.padding) + formatMetadata(line)
	case sectionRoute, sectionMethodOption, sectionMethodAnnotation:
		f.padding = 4
		line = formatServiceMeta(line, f.padding)
	case sectionAnnotation:
		f.padding = 4
		s, c := parseAndDivideInlineComment(line)

		tokens := parseAnnotationTokens(s)

		if f.topLvlSection == sectionService {
			if len(f.pending) == 0 {
				f.annotationComments = append(f.annotationComments, f.comments...)
				f.comments = nil
			}
			p := newPendingAnnotation(tokens, c, f.padding)
			p.before, f.trailer = f.trailer, nil
			f.pending = append(f.pending, p)
			return "", nil
		}

		line = fmt.Sprintf("%s%s", strings.Repeat(" ", f.padding), strings.Join(tokens, " "))
		line = c.appendInlineComment(line)
	default:
	}

	return prefix + line, nil
}

// isHeaderKey reports whether line is the header line of key: the key alone, or
// the key followed by whitespace (any Unicode space) or "=". A longer word that only starts with
// the key, such as "pathcasex", is not that header line.
func isHeaderKey(line, key string) bool {
	rest, ok := strings.CutPrefix(line, key)
	if !ok {
		return false
	}
	return rest == "" || rest[0] == '=' || strings.IndexFunc(rest, unicode.IsSpace) == 0
}

func (f *form) parseSection(line string) {
	switch {
	case isHeaderKey(line, "webrpc"):
		f.section = sectionWebRPC
		f.topLvlSection = sectionWebRPC
	case isHeaderKey(line, "name"):
		f.section = sectionName
		f.topLvlSection = sectionName
	case isHeaderKey(line, "version"):
		f.section = sectionVersion
		f.topLvlSection = sectionVersion
	case isHeaderKey(line, "basepath"):
		f.section = sectionBasepath
		f.topLvlSection = sectionBasepath
	case isHeaderKey(line, "pathcase"):
		f.section = sectionPathcase
		f.topLvlSection = sectionPathcase
	case strings.HasPrefix(line, "import"):
		f.section = sectionImport
		f.topLvlSection = sectionImport
	case strings.HasPrefix(line, "#"):
		f.section = sectionComment
	case strings.HasPrefix(line, "enum"):
		f.section = sectionEnum
		f.topLvlSection = sectionEnum
	case strings.HasPrefix(line, "type ") || strings.HasPrefix(line, "type\t"):
		f.section = sectionTypeAlias
		f.topLvlSection = sectionTypeAlias
	case strings.HasPrefix(line, "struct"):
		f.section = sectionStruct
		f.topLvlSection = sectionStruct
	case strings.HasPrefix(line, "service"):
		f.section = sectionService
		f.topLvlSection = sectionService
	case strings.HasPrefix(line, "error"):
		f.section = sectionError
		f.topLvlSection = sectionError
	case strings.HasPrefix(line, "-"):
		f.section = sectionField
	case strings.HasPrefix(line, "+") && f.topLvlSection == sectionService && isRouteLine(line):
		f.section = sectionRoute
	case strings.HasPrefix(line, "+") && f.topLvlSection == sectionService && isMethodOptionLine(line):
		f.section = sectionMethodOption
	case strings.HasPrefix(line, "+") && f.topLvlSection == sectionService && isMethodAnnotationLine(line):
		f.section = sectionMethodAnnotation
	case strings.HasPrefix(line, "+"):
		f.section = sectionTag
	case strings.HasPrefix(line, "@"):
		f.section = sectionAnnotation
	default:
		f.section = sectionUnknown
	}
}

func (f *form) commentsPrint() string {
	var lines string
	for _, c := range f.comments {
		lines += fmt.Sprintf("%s%s\n", strings.Repeat(" ", f.padding), c.getString())
	}

	f.comments = nil

	return lines
}

func (f *form) errorsPrint() string {
	codeLen, nameLen, descLen, httpLen := f.errors.getLenghts()

	if f.sortErrors {
		sort.Sort(f.errors)
	}

	var lines string
	for i, err := range f.errors {
		message := err.description
		if !err.bareMessage {
			message = `"` + message + `"`
		}
		line := fmt.Sprintf("error %-*d %-*s %s", codeLen, err.code, nameLen, err.name, message)
		if err.hasHTTP {
			line += fmt.Sprintf("%s HTTP %-*d", strings.Repeat(" ", descLen-len(message)), httpLen, err.httpCode)
		}
		lines += line

		if err.inlineComment != nil {
			lines += fmt.Sprintf(" %s", err.inlineComment.getString())
		}

		if i != len(f.errors)-1 {
			lines += "\n"
		}
	}

	f.errors = nil

	return lines
}

func (f *form) removeDoubleLines(s string) string {
	var modifiedLines []string
	var emptyLine bool

	for line := range strings.SplitSeq(s, "\n") {
		if line != "" || !emptyLine {
			modifiedLines = append(modifiedLines, line)
			emptyLine = line == ""
		}
	}

	return strings.Join(modifiedLines, "\n")
}

func reduceSpaces(input string) string {
	// Find the position of the comment-starting '#' character, if any.
	hashIndex := findCommentIndex(input)
	if hashIndex == -1 {
		// If there's no comment, just reduce spaces in the entire string
		return reduceSpacesInString(input)
	}

	// Separate the part before and after the '#'
	beforeHash := input[:hashIndex]
	afterHash := input[hashIndex:]

	// Reduce spaces in the part before the '#'
	reduced := reduceSpacesInString(beforeHash)
	if reduced != "" {
		reduced += " "
	}

	return reduced + afterHash
}

func reduceSpacesInString(s string) string {
	// Split the string and join using a single space
	parts := strings.Fields(s)
	return strings.Join(parts, " ")
}

func removeSpaces(input string) string {
	return strings.NewReplacer(" ", "", "\t", "").Replace(input)
}

func (f *form) migratePending() (string, []string) {
	var prefix strings.Builder
	f.writeAnnotationComments(&prefix, "  ")
	var lines []string
	for i, p := range f.pending {
		if len(p.lines) > 0 {
			lines = append(lines, p.before...)
		} else {
			for _, line := range p.before {
				prefix.WriteString(line + "\n")
			}
		}
		if i == len(f.pending)-1 && len(p.lines) > 0 {
			// Keep separating comments with the moved block, not adjacent
			// to the next method where they could become its documentation.
			lines = append(lines, f.trailer...)
			f.trailer = nil
		}
		if p.success != "" {
			prefix.WriteString(p.success + "\n")
		}
		lines = append(lines, p.lines...)
	}
	prefix.WriteString(f.trailerPrint())
	f.pending = nil
	return prefix.String(), lines
}

func (f *form) pendingPrint() string {
	if len(f.pending) == 0 {
		return ""
	}

	var b strings.Builder
	f.writeAnnotationComments(&b, "    ")
	for _, p := range f.pending {
		for _, line := range p.before {
			b.WriteString(line + "\n")
		}
		b.WriteString(p.old + "\n")
	}
	f.pending = nil

	return b.String() + f.trailerPrint()
}

func (f *form) writeAnnotationComments(b *strings.Builder, indent string) {
	for _, c := range f.annotationComments {
		b.WriteString(indent + c.getString() + "\n")
	}
	f.annotationComments = nil
}

// holdComments parks comments that follow a stashed annotation, so they keep
// the annotation's indentation and travel with it.
func (f *form) holdComments() {
	for _, c := range f.comments {
		f.trailer = append(f.trailer, strings.Repeat(" ", f.padding)+c.getString())
	}

	f.comments = nil
}

// holdBlank parks a blank line that follows a stashed annotation.
func (f *form) holdBlank() {
	f.trailer = append(f.trailer, "")
}

// trailerPrint writes the parked lines below the old-form annotation block.
func (f *form) trailerPrint() string {
	if len(f.trailer) == 0 {
		return ""
	}

	s := strings.Join(f.trailer, "\n") + "\n"
	f.trailer = nil

	return s
}

// parseAnnotationTokens splits the deprecated above-method form into one
// normalized `@name[:value]` token per annotation. The value stays raw so the
// formatter can quote it later; space-stripping here would corrupt multi-word
// values before the quoter sees them. The name/value split is on the first
// colon only, since values may contain colons.
func parseAnnotationTokens(s string) []string {
	parts := splitAboveMethodAnnotations(s)

	tokens := make([]string, 0, len(parts))
	for _, part := range parts {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(part, "@"), ":")
		name = removeSpaces(name)

		if !hasValue {
			tokens = append(tokens, "@"+name)

			continue
		}

		tokens = append(tokens, fmt.Sprintf("@%s:%s", name, strings.TrimSpace(value)))
	}

	return tokens
}

// splitAboveMethodAnnotations respects quoted strings and word tokens, where
// '@' is part of the value (for example an email address), just like the RIDL
// lexer. Only an '@' at a token boundary starts another annotation.
func splitAboveMethodAnnotations(s string) []string {
	var parts []string
	start := -1
	inQuote, escaped, inWord := false, false, false
	for i, r := range s {
		if inQuote {
			if escaped {
				escaped = false
			} else if r == '\\' {
				escaped = true
			} else if r == '"' {
				inQuote = false
			}
			continue
		}
		if isWordBreak(r) {
			inWord = false
			inQuote = r == '"'
			continue
		}
		if inWord {
			continue
		}
		if r == '@' {
			if start >= 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
			}
			start = i
		} else if isWordBeginning(r) {
			inWord = true
		}
	}
	if start >= 0 {
		parts = append(parts, strings.TrimSpace(s[start:]))
	}
	return parts
}

// formatMethodAnnotation normalizes a `+ @name[ = value]` meta-line. webrpc
// rejects more than one annotation per line, so `+ @a @b` is split.
func formatMethodAnnotation(line string, padding int) string {
	s, c := parseAndDivideInlineComment(line)
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "+"))

	indent := strings.Repeat(" ", padding)
	lines := make([]string, 0, 1)
	for _, token := range splitMethodAnnotations(body) {
		lines = append(lines, indent+"+ "+formatAnnotationToken(token))
	}

	return c.appendInlineComment(strings.Join(lines, "\n"))
}

// splitMethodAnnotations splits a `+ @a @b` body into one token per
// annotation. A value after ':' or '=' runs to the end of the line, so only a
// value-less annotation can be followed by another '@'.
func splitMethodAnnotations(body string) []string {
	var tokens []string

	for len(body) > 0 {
		body = strings.TrimLeft(body, " \t")
		if !strings.HasPrefix(body, "@") {
			break
		}

		body = body[1:]

		i := strings.IndexAny(body, ": \t=")
		if i < 0 {
			tokens = append(tokens, "@"+body)

			break
		}

		name := body[:i]
		rest := strings.TrimLeft(body[i:], " \t")
		if rest != "" && (rest[0] == ':' || rest[0] == '=') {
			if rest[0] == ':' {
				value := strings.TrimSpace(rest[1:])
				if !strings.HasPrefix(value, `"`) {
					// The old below-method parser collapsed whitespace in
					// bare colon values before exposing them to generators.
					rest = ":" + reduceSpacesInString(value)
				}
			}
			tokens = append(tokens, "@"+name+rest)

			break
		}

		if !strings.HasPrefix(rest, "@") {
			// Legacy `+ @success 200` accepts a space-separated value.
			tokens = append(tokens, "@"+name+" "+rest)

			break
		}

		tokens = append(tokens, "@"+name)
		body = rest
	}

	return tokens
}

// formatAnnotationToken formats one annotation token as `@name` or
// `@name = value`. A colon- or space-separated value is normalized to '=',
// except for legacy `@success`, which becomes a `success` option.
func formatAnnotationToken(token string) string {
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "@"))

	i := strings.IndexAny(body, ": \t=")
	if i < 0 {
		if body == "success" {
			return "success"
		}
		return "@" + removeSpaces(body)
	}

	name := removeSpaces(body[:i])
	rest := strings.TrimLeft(body[i:], " \t")
	if rest != "" && (rest[0] == ':' || rest[0] == '=') {
		rest = rest[1:]
	}

	// The former route option `+ @success` is now `+ success`.
	if name == "success" {
		rest = strings.TrimSpace(rest)
		if value, err := strconv.Unquote(rest); err == nil {
			rest = value
		}
		return strings.TrimSpace("success " + removeSpaces(rest))
	}

	// `+ @a =` is a parse error, so an empty value collapses to a bare name.
	value := strings.TrimSpace(rest)
	if value == "" {
		return "@" + name
	}

	return "@" + name + " = " + formatAnnotationValue(value)
}

// formatAnnotationValue renders an annotation value so webrpc re-reads it
// exactly. A bare value is a single word; a multi-word one must be quoted, but
// only when it holds no quote or backslash: webrpc cannot represent those in a
// quoted value, so such values are left for the parser to reject on its own.
func formatAnnotationValue(value string) string {
	if len(value) > 1 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		return value
	}

	if strings.ContainsAny(value, " \t") {
		if strings.ContainsAny(value, `"\`) {
			return value
		}

		return `"` + value + `"`
	}

	return value
}

var routeVerbs = []string{"GET", "QUERY", "POST", "PUT", "PATCH", "DELETE"}

// isRouteLine matches a method's REST route tag, e.g. "+ GET /{userId}".
func isRouteLine(line string) bool {
	parts := strings.Fields(strings.TrimPrefix(line, "+"))
	return len(parts) >= 2 && slices.Contains(routeVerbs, parts[0]) && strings.HasPrefix(parts[1], "/")
}

func formatServiceMeta(line string, padding int) string {
	if isMethodAnnotationLine(line) {
		return formatMethodAnnotation(line, padding)
	}
	s, c := parseAndDivideInlineComment(line)
	if isRouteLine(s) {
		parts := strings.Fields(strings.TrimPrefix(s, "+"))
		return c.appendInlineComment(fmt.Sprintf("%s+ %-6s %s", strings.Repeat(" ", padding), parts[0], parts[1]))
	}
	if name, value, ok := parseMethodOption(s); ok {
		return c.appendInlineComment(formatMethodOption(name, value, padding))
	}
	return strings.Repeat(" ", padding) + formatMetadata(line)
}

// isMethodAnnotationLine matches a method's `+ @name[ = value]` meta-line.
func isMethodAnnotationLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(line, "+")), "@")
}

// parseMethodOption recognizes reserved method option names, not annotations
// such as @error or longer names such as successful.
func parseMethodOption(line string) (name, value string, ok bool) {
	body := strings.TrimSpace(strings.TrimPrefix(line, "+"))
	parts := strings.SplitN(reduceSpacesInString(body), " ", 2)
	name = parts[0]
	if name != "success" && name != "error" {
		return "", "", false
	}
	if len(parts) == 2 {
		value = parts[1]
	}
	return name, value, true
}

func isMethodOptionLine(line string) bool {
	_, _, ok := parseMethodOption(line)
	return ok
}

// Both lists use a compact bar separator. Keep names, duplicates and order so
// schema validation can report invalid declarations without losing information.
func formatMethodOption(name, value string, padding int) string {
	values := strings.Split(value, "|")
	for i := range values {
		values[i] = reduceSpacesInString(values[i])
	}
	return strings.Repeat(" ", padding) + strings.TrimRight(fmt.Sprintf("+ %-7s %s", name, strings.Join(values, "|")), " ")
}

// splitMethodErrors migrates the removed signature suffix to a + error line.
// Previously formatting silently discarded everything after the final ')'.
func splitMethodErrors(signature string) (string, string, error) {
	end := strings.LastIndex(signature, ")")
	if end < 0 {
		return signature, "", nil // Argument formatting reports missing parentheses.
	}
	suffix := strings.TrimSpace(signature[end+1:])
	if suffix == "" {
		return signature, "", nil
	}
	parts := strings.SplitN(reduceSpacesInString(suffix), " ", 2)
	if parts[0] != "errors" {
		return "", "", fmt.Errorf("unexpected method suffix: %s", suffix)
	}
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("missing error names after method errors clause")
	}
	return signature[:end+1], parts[1], nil
}

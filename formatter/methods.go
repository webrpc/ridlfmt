package formatter

import (
	"slices"
	"strconv"
	"strings"
)

// orderMethodBlocks sorts routes by HTTP verb, followed by method options
// and annotations. Routes with the same verb retain their written order.
// It runs after formatting so migrated and existing annotations are ordered
// together, including methods whose signature contains a legacy errors clause.
func orderMethodBlocks(input string) string {
	var output, block []string
	var state form
	inMethod := false

	flush := func() {
		output = append(output, orderMethodOptions(block)...)
		block = nil
	}

	var migratedSuccess string
	lines := strings.Split(input, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if inMethod {
				block = append(block, line)
			} else {
				output = append(output, line)
			}
			continue
		}

		state.parseSection(trimmed)
		method := state.section == sectionField && state.topLvlSection == sectionService
		meta := state.section == sectionRoute || state.section == sectionMethodOption ||
			state.section == sectionMethodAnnotation || state.section == sectionTag
		if inMethod && !meta {
			flush()
			inMethod = false
		}
		if method {
			inMethod = true
			output = append(output, line)
			if migratedSuccess != "" {
				block = append(block, migratedSuccess)
				migratedSuccess = ""
			}
		} else if inMethod {
			block = append(block, line)
		} else {
			if state.section == sectionAnnotation && state.topLvlSection == sectionService {
				if option := migrateLegacySuccess(trimmed, lines[i+1:]); option != "" {
					migratedSuccess = option
					continue
				}
			}
			output = append(output, line)
		}
	}
	flush()
	return strings.Join(output, "\n")
}

// The formatter has already put method options, including inline routes,
// on separate lines. Inspect only this annotation's method and its options.
func migrateLegacySuccess(annotation string, following []string) string {
	if !strings.HasPrefix(annotation, "@success:") {
		return ""
	}
	s, c := parseAndDivideInlineComment(annotation)
	value := strings.TrimSpace(strings.TrimPrefix(s, "@success:"))
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	var seen [100]bool
	bodyless := false
	for part := range strings.SplitSeq(value, "|") {
		part = strings.TrimSpace(part)
		code, err := strconv.Atoi(part)
		if err != nil || code < 200 || code > 299 || strings.Trim(part, "0123456789") != "" || seen[code-200] {
			return ""
		}
		seen[code-200] = true
		bodyless = bodyless || code == 204 || code == 205
	}

	foundMethod, hasRoute := false, false
	for _, line := range following {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !foundMethod {
			if !strings.HasPrefix(line, "-") {
				return ""
			}
			if bodyless {
				signature, _ := parseAndDivideInlineComment(line)
				// An explicit output type can be an empty struct, but the
				// formatter does not resolve types across imports or aliases.
				if _, outputs, ok := strings.Cut(signature, "=>"); ok && strings.TrimSpace(outputs) != "()" {
					return ""
				}
			}
			foundMethod = true
			continue
		}
		if !strings.HasPrefix(line, "+") {
			break
		}
		if name, _, _ := parseMethodOption(line); name == "success" {
			return "" // An explicit + success takes precedence.
		}
		hasRoute = hasRoute || isRouteLine(line)
	}
	if !hasRoute {
		return ""
	}
	return c.appendInlineComment(formatMethodOption("success", value, 4))
}

type methodRoute struct {
	verb  string
	lines []string
}

func orderMethodOptions(block []string) []string {
	var routes []methodRoute
	var success, errors, options, annotations, comments []string
	for _, line := range block {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			comments = append(comments, line)
			continue
		}
		// Leading comments travel with their route, option, or annotation. Trailing
		// comments and blank lines stay at the end, above the next declaration.
		if isRouteLine(trimmed) {
			verb := strings.Fields(strings.TrimPrefix(trimmed, "+"))[0]
			routes = append(routes, methodRoute{verb: verb, lines: append(comments, line)})
		} else if name, _, ok := parseMethodOption(trimmed); ok {
			if name == "success" {
				success = append(success, comments...)
				success = append(success, line)
			} else {
				errors = append(errors, comments...)
				errors = append(errors, line)
			}
		} else if isMethodAnnotationLine(trimmed) {
			annotations = append(annotations, comments...)
			annotations = append(annotations, line)
		} else {
			options = append(options, comments...)
			options = append(options, line)
		}
		comments = nil
	}
	slices.SortStableFunc(routes, func(a, b methodRoute) int {
		return slices.Index(routeVerbs, a.verb) - slices.Index(routeVerbs, b.verb)
	})
	var result []string
	for _, route := range routes {
		result = append(result, route.lines...)
	}
	result = append(result, success...)
	result = append(result, errors...)
	result = append(result, options...)
	result = append(result, annotations...)
	return append(result, comments...)
}

// name: release-notes-main
// summary: Write a release's notes from its CHANGELOG.md section, with repository links pinned to the tag.
// effects: read, write-workspace
// parameters: --changelog:path=required; --tag:string=v<agent.Version>; --out:path=none (check only); --repo:string=required with --out
// example: go test -count=1 ./scripts/release-notes
// hash: 13e5971d8b58a4a2284aca9d4d0f6b0a17b24a394e2de12f79607c494de56ab0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/cristiangirlea/harness/internal/agent"
)

// defTail is a definition's rest of line: a destination with an optional title, or nothing
// when the destination follows on the next line; anything else makes the line paragraph text.
const defTail = `:[ \t]*(?:(<[^>\n]*>|\S+)(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'|\([^)\n]*\)))?[ \t]*)?$`

var (
	tagPattern   = regexp.MustCompile(`^v(\d+\.\d+\.\d+)$`)
	repoPattern  = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	linkRef      = regexp.MustCompile(`^ {0,3}\[([^\]]+)\]` + defTail)
	linkRefDest  = regexp.MustCompile(`(?m)^( {0,3}\[[^\]]+\]:[ \t]*)(<[^>\n]*>|\S+)(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'|\([^)\n]*\)))?[ \t]*$`)
	linkRefLine  = regexp.MustCompile(`(?m)^ {0,3}\[([^\]]+)\]` + defTail)
	nestedRef    = regexp.MustCompile(`(?m)^(?:(?:[ \t]*(?:[-*+]|\d+[.)]|>)[ \t]*)+|[ \t]{4,})\[([^\]]+)\]` + defTail)
	openTitle    = regexp.MustCompile(`(?m)^(?:[ \t]*(?:[-*+]|\d+[.)]|>)[ \t]*)*[ \t]*\[([^\]]+)\]:[ \t]*(?:<[^>\n]*>|\S+)[ \t]+(?:"[^"\n]*|'[^'\n]*|\([^)\n]*)$`)
	reference    = regexp.MustCompile(`(!?)\[([^\[\]]*)\](?:\[([^\[\]]*)\])?`)
	htmlTag      = regexp.MustCompile(`<[A-Za-z](?:[^<>"']|"[^"]*"|'[^']*')*>`)
	htmlLink     = regexp.MustCompile(`(?i)\s(src|href|srcset|poster|xlink:href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	inlineLink   = regexp.MustCompile(`(!?)\[(?:[^\[\]]|\[[^\[\]]*\])*\]\([ \t\n]*(<[^>\n]*>|(?:[^\s()<>]|\([^\s()<>]*\))+)(?:[ \t\n]+(?:"[^"\n]*"|'[^'\n]*'))?[ \t\n]*\)`)
	hasScheme    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	fence        = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	groupHeading = regexp.MustCompile(`^#{3,6}(\s|$)`)
	listItem     = regexp.MustCompile(`^\s*([-*+]|\d+[.)])(\s|$)`)
)

func main() {
	os.Exit(run(os.Args[1:], agent.Version, os.Stdout, os.Stderr))
}

func run(args []string, version string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("release-notes", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tag := fs.String("tag", "v"+version, "")
	repo := fs.String("repo", "", "")
	changelog := fs.String("changelog", "", "")
	out := fs.String("out", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return fail(stderr, "usage: --changelog FILE [--tag vX.Y.Z] [--out FILE --repo owner/name]")
	}
	if *changelog == "" {
		return fail(stderr, "--changelog is required")
	}
	if *out != "" && *repo == "" {
		return fail(stderr, "--repo is required with --out")
	}
	data, err := os.ReadFile(*changelog)
	if err != nil {
		return fail(stderr, "cannot read the changelog")
	}
	text, err := notes(string(data), *tag, version, *repo)
	if err != nil {
		return fail(stderr, err.Error())
	}
	if *out != "" {
		if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
			return fail(stderr, "cannot write the notes")
		}
	}
	answer, _ := json.Marshal(struct {
		Version string `json:"version"`
		Lines   int    `json:"lines"`
	}{version, strings.Count(text, "\n")})
	fmt.Fprintln(stdout, string(answer))
	return 0
}

func fail(stderr io.Writer, msg string) int {
	data, _ := json.Marshal(map[string]string{"error": msg})
	fmt.Fprintln(stderr, string(data))
	return 1
}

// notes returns the body of the tag's section, which must be the declared version's,
// with repository links pinned to the tag; an empty repo only checks the links.
func notes(changelog, tag, version, repo string) (string, error) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return "", fmt.Errorf("tag %s is not vX.Y.Z", tag)
	}
	if m[1] != version {
		return "", fmt.Errorf("tag %s does not match the declared version %s", tag, version)
	}
	if repo != "" && !repoPattern.MatchString(repo) {
		return "", fmt.Errorf("repo %s is not owner/name", repo)
	}
	heading := regexp.MustCompile(`^## \[` + regexp.QuoteMeta(m[1]) + `\](\s+-\s.*)?$`)
	lines := strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n")
	var sections []int
	var f fences
	for i, line := range lines {
		if !f.step(line) && strings.HasPrefix(line, "## ") {
			sections = append(sections, i)
		}
	}
	if f.open != "" {
		return "", errors.New("the changelog has an unclosed code fence")
	}
	section := "## [" + m[1] + "]"
	start, end, count := -1, len(lines), 0
	for n, i := range sections {
		if !heading.MatchString(lines[i]) {
			continue
		}
		count++
		start = i + 1
		if n+1 < len(sections) {
			end = sections[n+1]
		}
	}
	switch {
	case count == 0:
		return "", fmt.Errorf("no %s section in the changelog", section)
	case count > 1:
		return "", fmt.Errorf("%s appears %d times in the changelog", section, count)
	}
	body := lines[start:end]
	// Only the last section is followed by the file's link reference definitions.
	for len(body) > 0 && (strings.TrimSpace(body[len(body)-1]) == "" || end == len(lines) && linkRef.MatchString(body[len(body)-1])) {
		body = body[:len(body)-1]
	}
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	if empty(body) {
		return "", errors.New("the " + section + " section is empty")
	}
	text, err := pinLinks(body, labels(lines), repo, tag)
	if err != nil {
		return "", err
	}
	return text + "\n", nil
}

// empty reports a section with nothing but blank lines, group headings and link definitions.
func empty(body []string) bool {
	for _, line := range body {
		if strings.TrimSpace(line) != "" && !groupHeading.MatchString(line) && !linkRef.MatchString(line) {
			return false
		}
	}
	return true
}

// fences follows fenced code blocks: a fence closes only with its own marker, at least as
// long, and nothing after it.
type fences struct{ open string }

// step reports whether line is a fence line or inside a fence.
func (f *fences) step(line string) bool {
	m := fence.FindStringSubmatch(line)
	if f.open == "" {
		if m == nil || m[1][0] == '`' && strings.Contains(m[2], "`") {
			return false
		}
		f.open = m[1]
		return true
	}
	if m != nil && m[1][0] == f.open[0] && len(m[1]) >= len(f.open) && strings.TrimSpace(m[2]) == "" {
		f.open = ""
	}
	return true
}

// labels returns the normalised labels of the link definitions outside code fences.
func labels(lines []string) map[string]bool {
	found := map[string]bool{}
	var f fences
	for _, line := range lines {
		if m := linkRef.FindStringSubmatch(line); !f.step(line) && m != nil {
			found[label(m[1])] = true
		}
	}
	return found
}

func label(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// pinLinks rewrites repository-relative links outside code fences to the tag's files.
func pinLinks(body []string, defined map[string]bool, repo, tag string) (string, error) {
	var out, prose []string
	own := labels(body)
	var f fences
	flush := func() error {
		if len(prose) == 0 {
			return nil
		}
		text, err := pinProse(strings.Join(prose, "\n"), defined, own, repo, tag)
		out, prose = append(out, text), nil
		return err
	}
	for _, line := range body {
		opening := f.open == ""
		if !f.step(line) {
			prose = append(prose, line)
			continue
		}
		if opening {
			if err := flush(); err != nil {
				return "", err
			}
		}
		out = append(out, line)
	}
	if err := flush(); err != nil {
		return "", err
	}
	return strings.Join(out, "\n"), nil
}

func pinProse(text string, defined, own map[string]bool, repo, tag string) (string, error) {
	type target struct {
		from, to int
		image    bool
	}
	// Links are found in a copy with code spans blanked, so code text stays as written.
	masked := maskCode(text)
	if err := unpinnable(masked, defined, own); err != nil {
		return "", err
	}
	var targets []target
	for _, m := range linkRefDest.FindAllStringSubmatchIndex(masked, -1) {
		targets = append(targets, target{m[4], m[5], false})
	}
	links := 0
	for _, m := range inlineLink.FindAllStringSubmatchIndex(masked, -1) {
		targets = append(targets, target{m[4], m[5], m[3] > m[2]})
		links++
	}
	if n := strings.Count(masked, "]("); n != links {
		return "", fmt.Errorf("links the notes cannot read: %d of %d", n-links, n)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].from < targets[j].from })
	var b strings.Builder
	last := 0
	for _, t := range targets {
		if t.from < last {
			return "", errors.New("links the notes cannot read: a link inside a link definition")
		}
		pinned, err := pinTarget(text[t.from:t.to], repo, tag, t.image)
		if err != nil {
			return "", err
		}
		b.WriteString(text[last:t.from])
		b.WriteString(pinned)
		last = t.to
	}
	b.WriteString(text[last:])
	return b.String(), nil
}

// unpinnable refuses the link forms the notes cannot carry or point at the tag.
func unpinnable(masked string, defined, own map[string]bool) error {
	for _, m := range reference.FindAllStringSubmatchIndex(masked, -1) {
		name := masked[m[4]:m[5]]
		if m[6] >= 0 && m[7] > m[6] {
			name = masked[m[6]:m[7]]
		}
		if strings.HasPrefix(name, "^") {
			return fmt.Errorf("footnotes are not supported: [%s]", name)
		}
		if m[6] < 0 && m[1] < len(masked) && masked[m[1]] == '(' {
			continue
		}
		lineStart := strings.LastIndex(masked[:m[0]], "\n") + 1
		line, _, _ := strings.Cut(masked[lineStart:], "\n")
		if m[6] < 0 && strings.Trim(masked[lineStart:m[0]], " ") == "" && linkRefLine.MatchString(line) {
			continue
		}
		switch key := label(name); {
		case !defined[key]:
		case !own[key]:
			return fmt.Errorf("link [%s] is defined outside the section", name)
		case m[3] > m[2]:
			return fmt.Errorf("image [%s] by reference: write it as an inline image", name)
		}
	}
	if m := openTitle.FindStringSubmatch(masked); m != nil {
		return fmt.Errorf("link definition [%s] has a title over two lines: put it on one line", m[1])
	}
	if m := nestedRef.FindStringSubmatch(masked); m != nil {
		return fmt.Errorf("link definition [%s] is not at the start of a line: put it there", m[1])
	}
	for _, m := range linkRefLine.FindAllStringSubmatchIndex(masked, -1) {
		name := masked[m[2]:m[3]]
		if m[4] < 0 {
			return fmt.Errorf("link definition [%s] has no destination on its line", name)
		}
		if m[0] == 0 {
			continue
		}
		prev := masked[strings.LastIndex(masked[:m[0]-1], "\n")+1 : m[0]-1]
		if strings.TrimSpace(prev) != "" && !linkRef.MatchString(prev) && !strings.HasPrefix(strings.TrimSpace(prev), "#") {
			return fmt.Errorf("line [%s]: is paragraph text, not a link definition: put a blank line before it", name)
		}
	}
	for _, tag := range htmlTag.FindAllString(masked, -1) {
		for _, m := range htmlLink.FindAllStringSubmatch(tag, -1) {
			dests := []string{m[2] + m[3] + m[4]}
			if strings.EqualFold(m[1], "srcset") {
				dests = nil
				for _, candidate := range strings.Split(m[2]+m[3]+m[4], ",") {
					if f := strings.Fields(candidate); len(f) > 0 {
						dests = append(dests, f[0])
					}
				}
			}
			for _, dest := range dests {
				if !external(dest) {
					return fmt.Errorf("HTML link %s: write it as a Markdown link", dest)
				}
			}
		}
	}
	return nil
}

// external reports a target that names no file in the repository.
func external(dest string) bool {
	return dest == "" || strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "//") || hasScheme.MatchString(dest)
}

// maskCode returns text with the inside of each backtick code span replaced byte for byte;
// a span cannot cross a blank line or a new list item, as in Markdown.
func maskCode(text string) string {
	b := []byte(text)
	run := func(i int) int {
		n := 0
		for i+n < len(b) && b[i+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(b); {
		n := run(i)
		if n == 0 {
			i++
			continue
		}
		closing := -1
		for j := i + n; j < len(b); {
			if b[j] == '\n' && blockEnds(b[j+1:]) {
				break
			}
			if m := run(j); m > 0 {
				if m == n {
					closing = j
					break
				}
				j += m
				continue
			}
			j++
		}
		if closing < 0 {
			i += n
			continue
		}
		for k := i + n; k < closing; k++ {
			if b[k] != '\n' {
				b[k] = 'x'
			}
		}
		i = closing + n
	}
	return string(b)
}

// blockEnds reports whether the next line is blank or starts a list item.
func blockEnds(next []byte) bool {
	line, _, _ := strings.Cut(string(next), "\n")
	return strings.TrimSpace(line) == "" || listItem.MatchString(line)
}

// pinTarget points a relative link at the tag: blob pages for links, raw files for images.
func pinTarget(dest, repo, tag string, image bool) (string, error) {
	inner := strings.TrimSuffix(strings.TrimPrefix(dest, "<"), ">")
	if external(inner) {
		return dest, nil
	}
	path := strings.TrimPrefix(strings.TrimPrefix(inner, "/"), "./")
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return dest, fmt.Errorf("link %s leaves the repository", inner)
		}
	}
	if repo == "" {
		return dest, nil
	}
	kind := "blob"
	if image {
		kind = "raw"
	}
	url := "https://github.com/" + repo + "/" + kind + "/" + tag + "/" + path
	if dest != inner {
		return "<" + url + ">", nil
	}
	return url, nil
}

// name: release-notes-tests
// summary: Check the release notes section, link rewriting, trailing link references and input errors.
// effects: read
// parameters: none
// example: go test -count=1 ./scripts/release-notes
// hash: 421a89b6accc35b03aab785fac6f826f6bec199b570755fd4a6823c983d48825
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const changelog = `# Changelog

Intro text.

## [Unreleased]

### Added

- Something not yet released.

## [0.3.0] - 2026-12-19

Changes before the changelog are in [the comparison](https://example.invalid/compare/v0.2.0...v0.3.0).

### Added

- [` + "`hrn tool`" + `](docs/tool.md) does a thing; see [the section](#added) and [mail](mailto:a@example.invalid).

### Fixed

- A fix, see [the guide](docs/guide.md#part) and [CONTRIBUTING](CONTRIBUTING.md).

## [0.2.0] - 2026-11-26

The first tagged release.

[Unreleased]: https://example.invalid/compare/v0.3.0...HEAD
[0.3.0]: https://example.invalid/compare/v0.2.0...v0.3.0
[0.2.0]: https://example.invalid/releases/tag/v0.2.0
`

func TestNotesAreTheTagsSectionWithRepositoryLinksPinnedToTheTag(t *testing.T) {
	got, err := notes(changelog, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := "Changes before the changelog are in [the comparison](https://example.invalid/compare/v0.2.0...v0.3.0).\n\n" +
		"### Added\n\n" +
		"- [`hrn tool`](https://github.com/owner/repo/blob/v0.3.0/docs/tool.md) does a thing; see [the section](#added) and [mail](mailto:a@example.invalid).\n\n" +
		"### Fixed\n\n" +
		"- A fix, see [the guide](https://github.com/owner/repo/blob/v0.3.0/docs/guide.md#part) and [CONTRIBUTING](https://github.com/owner/repo/blob/v0.3.0/CONTRIBUTING.md).\n"
	if got != want {
		t.Fatalf("notes:\n%s\nwant:\n%s", got, want)
	}
}

func TestNotesOfTheLastSectionLeaveOutTheLinkReferences(t *testing.T) {
	got, err := notes(changelog, "v0.2.0", "0.2.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got != "The first tagged release.\n" {
		t.Fatalf("notes = %q", got)
	}
}

func TestNotesRefuseBadInput(t *testing.T) {
	cases := []struct {
		name, text, tag, version, repo, want string
	}{
		{"tag is not a version", changelog, "0.3.0", "0.3.0", "owner/repo", "tag 0.3.0 is not vX.Y.Z"},
		{"tag is a pre-release", changelog, "v0.3.0-rc1", "0.3.0-rc1", "owner/repo", "tag v0.3.0-rc1 is not vX.Y.Z"},
		{"tag is not the declared version", changelog, "v0.3.0", "0.2.0", "owner/repo", "tag v0.3.0 does not match the declared version 0.2.0"},
		{"section is missing", changelog, "v0.4.0", "0.4.0", "owner/repo", "no ## [0.4.0] section in the changelog"},
		{"section is repeated", changelog + "\n## [0.3.0]\n\n- Again.\n", "v0.3.0", "0.3.0", "owner/repo", "## [0.3.0] appears 2 times in the changelog"},
		{"section is empty", "## [0.3.0] - 2026-12-19\n\n## [0.2.0]\n\n- Old.\n", "v0.3.0", "0.3.0", "owner/repo", "the ## [0.3.0] section is empty"},
		{"last section holds only link references", "## [0.3.0]\n\n[0.3.0]: https://example.invalid/\n", "v0.3.0", "0.3.0", "owner/repo", "the ## [0.3.0] section is empty"},
		{"repository is not owner/name", changelog, "v0.3.0", "0.3.0", "repo", "repo repo is not owner/name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := notes(c.text, c.tag, c.version, c.repo)
			if err == nil || err.Error() != c.want {
				t.Fatalf("err = %v; want %q", err, c.want)
			}
		})
	}
}

func TestRunWritesTheNotesAndAnswersInJSON(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "CHANGELOG.md")
	out := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(in, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tag", "v0.2.0", "--repo", "owner/repo", "--changelog", in, "--out", out}, "0.2.0", &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if got := stdout.String(); got != "{\"version\":\"0.2.0\",\"lines\":1}\n" {
		t.Fatalf("stdout = %q", got)
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "The first tagged release.\n" {
		t.Fatalf("notes file = %q, %v", data, err)
	}
}

func TestRunWithoutTagOrOutChecksTheDeclaredVersionAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "CHANGELOG.md")
	if err := os.WriteFile(in, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--changelog", in}, "0.3.0", &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if got := stdout.String(); got != "{\"version\":\"0.3.0\",\"lines\":9}\n" {
		t.Fatalf("stdout = %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("dir holds %d entries, %v", len(entries), err)
	}
}

func TestNotesWithoutARepositoryLeaveLinksAsTheyAre(t *testing.T) {
	got, err := notes(changelog, "v0.3.0", "0.3.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "](docs/tool.md)") || strings.Contains(got, "github.com") {
		t.Fatalf("notes = %q", got)
	}
}

func TestRunFailsWithAnErrorObjectAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "CHANGELOG.md")
	out := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(in, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing section", []string{"--tag", "v0.4.0", "--repo", "owner/repo", "--changelog", in, "--out", out}, "no ## [0.4.0] section in the changelog"},
		{"unreadable changelog", []string{"--tag", "v0.4.0", "--repo", "owner/repo", "--changelog", filepath.Join(dir, "none.md"), "--out", out}, "cannot read the changelog"},
		{"no changelog", []string{"--tag", "v0.4.0", "--repo", "owner/repo", "--out", out}, "--changelog is required"},
		{"out without repo", []string{"--tag", "v0.4.0", "--changelog", in, "--out", out}, "--repo is required with --out"},
		{"default tag without a section", []string{"--changelog", in}, "no ## [0.4.0] section in the changelog"},
		{"unwritable out", []string{"--tag", "v0.2.0", "--repo", "owner/repo", "--changelog", in, "--out", filepath.Join(dir, "none", "notes.md")}, "cannot write the notes"},
		{"stray argument", []string{"--changelog", in, "extra"}, "usage: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			version := "0.4.0"
			if c.name == "unwritable out" {
				version = "0.2.0"
			}
			if code := run(c.args, version, &stdout, &stderr); code != 1 {
				t.Fatalf("exit %d", code)
			}
			if !strings.Contains(stderr.String(), `{"error":"`+c.want) || stdout.Len() != 0 {
				t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("notes file exists: %v", err)
			}
		})
	}
}

func TestNotesKeepASectionWholeAroundAFencedHeading(t *testing.T) {
	text := "## [0.3.0]\n\n- Before.\n\n```md\n## not a heading\n[x](docs/x.md)\n```\n\n- After, see [y](docs/y.md).\n\n## [0.2.0]\n\n- Old.\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := "- Before.\n\n```md\n## not a heading\n[x](docs/x.md)\n```\n\n- After, see [y](https://github.com/owner/repo/blob/v0.3.0/docs/y.md).\n"
	if got != want {
		t.Fatalf("notes = %q", got)
	}
	if _, err := notes("## [0.3.0]\n\n```\n- Open.\n", "v0.3.0", "0.3.0", ""); err == nil || err.Error() != "the changelog has an unclosed code fence" {
		t.Fatalf("err = %v", err)
	}
}

func TestNotesKeepAMiddleSectionsLinkDefinitionsPinnedToTheTag(t *testing.T) {
	text := "## [0.3.0]\n\n- See [the guide][g].\n\n[g]: docs/guide.md\n\n## [0.2.0]\n\n- Old.\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got != "- See [the guide][g].\n\n[g]: https://github.com/owner/repo/blob/v0.3.0/docs/guide.md\n" {
		t.Fatalf("notes = %q", got)
	}
}

func TestNotesPinEveryRelativeLinkForm(t *testing.T) {
	text := "## [0.3.0]\n\n" +
		"- [t](docs/g.md \"Guide\") [a](<docs/a b.md>) ![i](docs/images/i.png) [r](/docs/r.md)\n" +
		"  [wrapped\n  text](./docs/w.md) [u](https://example.invalid/x) [m](mailto:a@example.invalid) [h](#top) [p](//example.invalid/p)\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	blob := "https://github.com/owner/repo/blob/v0.3.0/"
	want := "- [t](" + blob + "docs/g.md \"Guide\") [a](<" + blob + "docs/a b.md>) ![i](https://github.com/owner/repo/raw/v0.3.0/docs/images/i.png) [r](" + blob + "docs/r.md)\n" +
		"  [wrapped\n  text](" + blob + "docs/w.md) [u](https://example.invalid/x) [m](mailto:a@example.invalid) [h](#top) [p](//example.invalid/p)\n"
	if got != want {
		t.Fatalf("notes:\n%s\nwant:\n%s", got, want)
	}
}

func TestNotesRefuseLinksTheyCannotPin(t *testing.T) {
	cases := []struct{ name, line, want string }{
		{"parent path", "- [up](../x.md)", "link ../x.md leaves the repository"},
		{"parent path in a definition", "- See [up][up].\n\n[up]: docs/../../x.md", "link docs/../../x.md leaves the repository"},
		{"nested parentheses in the target", "- [w](docs/a_((b)).md)", "links the notes cannot read: 1 of 1"},
		{"a link as a definition's target", "- See [a].\n\n[a]: [b](docs/c.md)", "links the notes cannot read: a link inside a link definition"},
		{"a footnote", "- A note[^1].\n\n[^1]: docs/x.md", "footnotes are not supported: [^1]"},
		{"an image by reference", "- ![i][i]\n\n[i]: docs/i.png", "image [i] by reference: write it as an inline image"},
		{"a definition's destination on the next line", "- See [a].\n\n[a]:\n  docs/a.md", "link definition [a] has no destination on its line"},
		{"a definition inside a paragraph", "- See [a].\n  [a]: docs/a.md", "line [a]: is paragraph text, not a link definition: put a blank line before it"},
		{"an HTML image", "- <img alt=\"i\" src=\"docs/i.png\">", "HTML link docs/i.png: write it as a Markdown link"},
		{"an HTML link", "- <a href='docs/a.md'>a</a>", "HTML link docs/a.md: write it as a Markdown link"},
		{"an HTML image set", "- <picture><source srcset=\"https://example.invalid/l.png 1x, docs/d.png 2x\"></picture>", "HTML link docs/d.png: write it as a Markdown link"},
		{"an HTML attribute holding >", "- <img alt=\"a > b\" src=\"docs/i.png\">", "HTML link docs/i.png: write it as a Markdown link"},
		{"a definition behind a list marker", "- See [a].\n\n- [a]: docs/a.md", "link definition [a] is not at the start of a line: put it there"},
		{"a definition behind a quote", "- See [a].\n\n> [a]: docs/a.md", "link definition [a] is not at the start of a line: put it there"},
		{"a definition behind a list marker, its destination on the next line", "- See [a].\n\n- [a]:\n  docs/a.md", "link definition [a] is not at the start of a line: put it there"},
		{"a definition's title on two lines", "- See [a].\n\n[a]: docs/a.md 'first\nsecond'", "link definition [a] has a title over two lines: put it on one line"},
		{"a listed definition's title on two lines", "- See [a].\n\n- [a]: docs/a.md (first\n  second)", "link definition [a] has a title over two lines: put it on one line"},
		{"a definition indented four spaces", "1. See [a].\n\n    [a]: docs/a.md", "link definition [a] is not at the start of a line: put it there"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The check holds without a repository too, so CI's dry run catches it.
			for _, repo := range []string{"owner/repo", ""} {
				_, err := notes("## [0.3.0]\n\n"+c.line+"\n\n## [0.2.0]\n\n- Old.\n", "v0.3.0", "0.3.0", repo)
				if err == nil || err.Error() != c.want {
					t.Fatalf("repo %q: err = %v; want %q", repo, err, c.want)
				}
			}
		})
	}
}

func TestNotesFindTheExactVersionInACRLFChangelog(t *testing.T) {
	text := "## [0.3.0-rc1] - 2026-12-01\r\n\r\n- Candidate.\r\n\r\n## [0.3.10]\r\n\r\n- Later.\r\n\r\n## [0.3.0]\r\n\r\n- The release.\r\n\r\n## [0.2.0]\r\n\r\n- Old.\r\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got != "- The release.\n" {
		t.Fatalf("notes = %q", got)
	}
}

func TestNotesRefuseASectionWithOnlyGroupHeadings(t *testing.T) {
	_, err := notes("## [0.3.0] - 2026-12-19\n\n### Added\n\n### Fixed\n\n## [0.2.0]\n\n- Old.\n", "v0.3.0", "0.3.0", "owner/repo")
	if err == nil || err.Error() != "the ## [0.3.0] section is empty" {
		t.Fatalf("err = %v", err)
	}
}

func TestNotesKeepCodeSpansAndPinBalancedParentheses(t *testing.T) {
	text := "## [0.3.0]\n\n- Prints `[name](path)` and ``a `[x](y)` b`` lines; see [`tool`](docs/t.md),\n" +
		"  [w](https://example.invalid/wiki/Foo_(bar)) and [p](docs/a_(b).md).\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	blob := "https://github.com/owner/repo/blob/v0.3.0/"
	want := "- Prints `[name](path)` and ``a `[x](y)` b`` lines; see [`tool`](" + blob + "docs/t.md),\n" +
		"  [w](https://example.invalid/wiki/Foo_(bar)) and [p](" + blob + "docs/a_(b).md).\n"
	if got != want {
		t.Fatalf("notes:\n%s\nwant:\n%s", got, want)
	}
}

func TestNotesPinALinkAfterAStrayBacktickInAnEarlierItem(t *testing.T) {
	text := "## [0.3.0]\n\n- Use the ` key.\n- See [g](docs/g.md) and `foo`.\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := "- Use the ` key.\n- See [g](https://github.com/owner/repo/blob/v0.3.0/docs/g.md) and `foo`.\n"
	if got != want {
		t.Fatalf("notes = %q", got)
	}
}

func TestNotesRefuseAReferenceDefinedOutsideTheSection(t *testing.T) {
	cases := []struct{ name, text string }{
		{"a middle section", "## [0.3.0]\n\n- See [the guide][g].\n\n## [0.2.0]\n\n- Old.\n\n[g]: docs/guide.md\n"},
		{"the last section", "## [0.3.0]\n\n- Compare [0.3.0].\n\n[0.3.0]: https://example.invalid/compare\n"},
		{"a reference before a colon", "## [0.3.0]\n\n- Reverts [0.2.0]: see the comparison.\n\n## [0.2.0]\n\n- Old.\n\n[0.2.0]: https://example.invalid/compare\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := notes(c.text, "v0.3.0", "0.3.0", ""); err == nil || !strings.HasPrefix(err.Error(), "link [") || !strings.HasSuffix(err.Error(), "] is defined outside the section") {
				t.Fatalf("err = %v", err)
			}
		})
	}
	// Bracketed text that names no definition stays plain text.
	got, err := notes("## [0.3.0]\n\n- [ ] Not a link, [nor this].\n", "v0.3.0", "0.3.0", "owner/repo")
	if err != nil || got != "- [ ] Not a link, [nor this].\n" {
		t.Fatalf("notes = %q, %v", got, err)
	}
}

func TestNotesCloseAFenceOnlyWithItsOwnMarkerAndLength(t *testing.T) {
	text := "## [0.3.0]\n\n- Before.\n\n````md\n```\n## not a heading\n[x](docs/x.md)\n```go\n````\n\n~~~\n[t](docs/t.md)\n~~~\n\n- After, see [y](docs/y.md).\n\n## [0.2.0]\n\n- Old.\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := "- Before.\n\n````md\n```\n## not a heading\n[x](docs/x.md)\n```go\n````\n\n~~~\n[t](docs/t.md)\n~~~\n\n- After, see [y](https://github.com/owner/repo/blob/v0.3.0/docs/y.md).\n"
	if got != want {
		t.Fatalf("notes = %q", got)
	}
	// A closer with an info string is text inside the fence, so this fence never closes.
	if _, err := notes("## [0.3.0]\n\n```\n- Open.\n```go\n", "v0.3.0", "0.3.0", ""); err == nil || err.Error() != "the changelog has an unclosed code fence" {
		t.Fatalf("err = %v", err)
	}
}

func TestNotesAcceptOrdinaryTextBesideTheRefusedForms(t *testing.T) {
	text := "## [0.3.0]\n\n" +
		"```x```\n" +
		"- See [the guide][g], [the notes][n], <https://example.invalid/a> and <a href=\"https://example.invalid/b\">b</a>.\n" +
		"- [ ] An open task, [x] a closed one.\n" +
		"- [Breaking]: the flag was removed.\n" +
		"- [Windows]: the \"quoted\" word stays.\n\n" +
		"[0.2.0]: see the comparison.\n\n" +
		"### Links\n" +
		"[g]: docs/guide.md\n" +
		"[n]: docs/notes.md\n\n" +
		"## [0.2.0]\n\n- Old.\n"
	got, err := notes(text, "v0.3.0", "0.3.0", "owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	blob := "https://github.com/owner/repo/blob/v0.3.0/"
	want := "```x```\n" +
		"- See [the guide][g], [the notes][n], <https://example.invalid/a> and <a href=\"https://example.invalid/b\">b</a>.\n" +
		"- [ ] An open task, [x] a closed one.\n" +
		"- [Breaking]: the flag was removed.\n" +
		"- [Windows]: the \"quoted\" word stays.\n\n" +
		"[0.2.0]: see the comparison.\n\n" +
		"### Links\n" +
		"[g]: " + blob + "docs/guide.md\n" +
		"[n]: " + blob + "docs/notes.md\n"
	if got != want {
		t.Fatalf("notes:\n%s\nwant:\n%s", got, want)
	}
}

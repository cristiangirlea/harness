package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxPackInput  = 8 << 20
	maxPackReply  = 1 << 20
	maxPackIndex  = 2 << 20
	maxPackSource = 2 << 20
	maxPackFiles  = 512
	maxPackTask   = 4096
	maxPackBytes  = 65536
	maxPackTokens = maxPackBytes / 4
	packVersion   = 1
)

type packRequest struct {
	paths    map[string]string
	Version  int               `json:"version"`
	Revision string            `json:"revision"`
	IndexSHA string            `json:"index_sha256"`
	Index    string            `json:"index"`
	Sources  map[string]string `json:"sources"`
	Task     string            `json:"task"`
	Bytes    int               `json:"bytes"`
	Tokens   int               `json:"tokens"`
}

type packReply struct {
	Version  int           `json:"version"`
	Revision string        `json:"revision"`
	IndexSHA string        `json:"index_sha256"`
	Status   string        `json:"status"`
	Reason   string        `json:"reason"`
	Rendered string        `json:"rendered"`
	Digest   string        `json:"digest"`
	Items    []packExcerpt `json:"items"`
}

type packExcerpt struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Reason       string `json:"reason"`
	First        int    `json:"first"`
	Last         int    `json:"last"`
	From         int    `json:"from"`
	To           int    `json:"to"`
	Start        int    `json:"start"`
	End          int    `json:"end"`
	Body         bool   `json:"body"`
	SourceDigest string `json:"source_digest"`
}

func packHash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func packHex(s string) bool {
	return len(s) == 2*sha256.Size && strings.Trim(s, "0123456789abcdef") == ""
}

// Reject ambiguous encodings before decoding or comparing source identities.
func packJSON(raw []byte, dst any) bool {
	if !utf8.Valid(raw) || hasLoneSurrogateEscape(raw) || !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	values := 0
	var visit func(int, bool) bool
	visit = func(depth int, paths bool) bool {
		values++
		if depth > 10 || values > 65536 {
			return false
		}
		token, err := dec.Token()
		if err != nil || token == nil {
			return false
		}
		open, container := token.(json.Delim)
		if !container {
			return true
		}
		seen := map[string]bool{}
		for dec.More() {
			key := ""
			if open == '{' {
				field, err := dec.Token()
				name, ok := field.(string)
				if err != nil || !ok || seen[name] || !paths && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_0123456789") != "" {
					return false
				}
				seen[name] = true
				key = name
			}
			if !visit(depth+1, depth == 0 && key == "sources") {
				return false
			}
		}
		if _, reply := dst.(*packReply); reply && open == '{' {
			if depth == 0 && len(seen) != 8 || depth == 2 && len(seen) != 11 {
				return false
			}
		}
		_, err = dec.Token()
		return err == nil
	}
	if !visit(0, false) {
		return false
	}
	if dst == nil {
		return true
	}
	typed := json.NewDecoder(bytes.NewReader(raw))
	typed.DisallowUnknownFields()
	return typed.Decode(dst) == nil
}

func readPackInput(raw []byte) (packRequest, error) {
	invalid := errors.New("retrieval pack: invalid request")
	var r packRequest
	if len(raw) > maxPackInput || !packJSON(raw, &r) || r.Version != packVersion ||
		!packHex(r.Revision) || !packHex(r.IndexSHA) || strings.TrimSpace(r.Task) == "" ||
		len(r.Task) > maxPackTask || strings.ContainsRune(r.Task, 0) || r.Bytes <= 0 || r.Bytes > maxPackBytes ||
		r.Tokens <= 0 || r.Tokens > maxPackTokens || len(r.Sources) == 0 || len(r.Sources) > maxPackFiles {
		return r, invalid
	}
	if r.Index == "" {
		return r, errors.New("retrieval pack: missing index")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(r.Index)
	if err != nil || len(data) > maxPackIndex || strings.ContainsAny(r.Index, "\r\n") {
		return r, invalid
	}
	if packHash(data) != r.IndexSHA {
		return r, errors.New("retrieval pack: stale index")
	}
	h := sha256.New()
	total := 0
	for _, p := range slices.Sorted(maps.Keys(r.Sources)) {
		text := r.Sources[p]
		total += len(text)
		if total > maxPackSource || p == "." || p == ".." || path.Clean(p) != p || strings.HasPrefix(p, "../") || path.IsAbs(p) ||
			strings.ContainsAny(p, "\\:") || strings.ContainsFunc(p, func(c rune) bool { return unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) }) || strings.ContainsRune(text, 0) {
			return r, invalid
		}
		fmt.Fprintf(h, "%s%c%s%c", p, 0, text, 0)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != r.Revision {
		return r, errors.New("retrieval pack: stale source")
	}
	// The pinned selector owns the index schema. Retain the ID-to-path binding for each excerpt.
	var idx struct {
		Symbols []struct {
			ID         string
			Definition struct{ Path string }
		}
	}
	if !packJSON(data, nil) || json.Unmarshal(data, &idx) != nil {
		return r, invalid
	}
	r.paths = make(map[string]string)
	for _, s := range idx.Symbols {
		if _, dup := r.paths[s.ID]; dup || s.ID == "" {
			return r, invalid
		}
		r.paths[s.ID] = s.Definition.Path
	}
	return r, nil
}

func (r packRequest) verified(raw []byte) ([]byte, bool) {
	var reply packReply
	if len(raw) == 0 || len(raw) > maxPackReply || bytes.Count(raw, []byte("\n")) != 1 || raw[len(raw)-1] != '\n' ||
		!packJSON(raw, &reply) || reply.Version != packVersion || reply.Revision != r.Revision ||
		reply.IndexSHA != r.IndexSHA || len(reply.Rendered) > r.Bytes || (len(reply.Rendered)+3)/4 > r.Tokens ||
		reply.Digest != packHash([]byte(reply.Rendered)) || !reply.coverage() {
		return nil, false
	}
	seen := make(map[string]bool)
	hashes := make(map[string]string)
	cursor := 0
	for i, x := range reply.Items {
		source, ok := r.Sources[x.Path]
		if ok && hashes[x.Path] == "" {
			hashes[x.Path] = packHash([]byte(source))
		}
		if !ok || seen[x.ID] || r.paths[x.ID] != x.Path || x.From < 0 || x.From >= x.To || x.To > len(source) ||
			x.End <= x.Start || x.End > len(reply.Rendered) || x.SourceDigest != hashes[x.Path] ||
			x.First != strings.Count(source[:x.From], "\n")+1 || x.Last != strings.Count(source[:x.To], "\n")+1 {
			return nil, false
		}
		seen[x.ID] = true
		prefix := fmt.Sprintf("%s:%d\n", x.Path, x.First)
		if i > 0 {
			prefix = "\n" + prefix
		}
		if x.Start != cursor+len(prefix) || reply.Rendered[cursor:x.Start] != prefix ||
			reply.Rendered[x.Start:x.End] != source[x.From:x.To] {
			return nil, false
		}
		cursor = x.End
	}
	if cursor != len(reply.Rendered) {
		return nil, false
	}
	return raw, true
}

func (r packReply) coverage() bool {
	n := len(r.Items)
	switch r.Status {
	case "no match", "budget exhausted":
		return n == 0 && r.Reason == ""
	case "stale":
		return n == 0 && (r.Reason == "" || r.Reason == "index digest mismatch")
	case "ambiguous":
		for _, x := range r.Items {
			if x.Body || x.Reason != "alternative" {
				return false
			}
		}
		return r.Reason == "incomplete alternatives" || r.Reason == "" && n >= 2
	case "partial":
		switch r.Reason {
		case "declaration unavailable":
			return n == 0
		case "body unavailable", "body exceeds budget":
			return n == 1 && !r.Items[0].Body && r.Items[0].Reason == "target"
		case "test unavailable", "test exceeds budget":
			return n == 1 && r.Items[0].Body && r.Items[0].Reason == "target"
		}
	case "complete":
		if n == 0 || r.Reason != "" || r.Items[0].Reason != "target" {
			return false
		}
		if n == 1 {
			return true
		}
		if !r.Items[0].Body || !r.Items[1].Body || r.Items[1].Reason != "referencing test" {
			return false
		}
		for _, x := range r.Items[2:] {
			if x.Body || x.Reason != "direct reference" {
				return false
			}
		}
		return true
	}
	return false
}

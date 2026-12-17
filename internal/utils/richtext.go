package utils

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

// Rich-text notes. Activity notes, Team Board comments and Outcome notes are
// stored as sanitized HTML in their existing column (no new column). Older
// rows are plain text and stay that way: a value with no "<" in it is plain
// text and is stored and returned unchanged (newlines preserved), see
// SanitizeRichText. The editor writes only the elements allowed below; its
// @mentions are <span data-mention="<userId>">@First Last</span>.

// MaxRichTextBytes is the hard cap on a raw (client-sent) rich-text body.
const MaxRichTextBytes = 20000

// RichTextElements is the allow-list of elements a note may keep. Any other
// element loses its tag but keeps its text (script/style lose their content
// too: it is code, not text).
var RichTextElements = []string{
	"p", "br", "strong", "b", "em", "i", "u", "s", "strike", "ul", "ol", "li",
	"blockquote", "code", "pre", "a", "h2", "h3", "hr", "span",
}

var mentionAttrRe = regexp.MustCompile(`^[0-9]{1,18}$`)

var richTextPolicy = newRichTextPolicy()

func newRichTextPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements(RichTextElements...)
	p.AllowAttrs("href").OnElements("a")
	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.RequireParseableURLs(true)
	p.AllowAttrs("data-mention").Matching(mentionAttrRe).OnElements("span")
	return p
}

// SanitizeRichText returns the allow-listed HTML of s. A value with no "<"
// is legacy/plain text and comes back unchanged. Idempotent.
func SanitizeRichText(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	out := richTextPolicy.Sanitize(s)
	// bluemonday leaves only <a href="..."> (it escapes quotes inside the
	// value), so the forced attributes are added in one fixed order here.
	out = anchorRe.ReplaceAllString(out, `<a href="$1" target="_blank" rel="noopener noreferrer nofollow">`)
	return strings.TrimSpace(out)
}

var anchorRe = regexp.MustCompile(`<a href="([^"]*)">`)

// RichTextIsEmpty reports whether s (raw or sanitized) has no text and no
// horizontal rule, e.g. "", "<p></p>", "<p><br></p>".
func RichTextIsEmpty(s string) bool {
	if strings.TrimSpace(HTMLToText(s)) != "" {
		return false
	}
	return !hasElement(s, "hr")
}

func hasElement(s, name string) bool {
	if !strings.Contains(s, "<") {
		return false
	}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			if n, _ := z.TagName(); string(n) == name {
				return true
			}
		}
	}
}

// RichTextProblem is why CleanRichText refused a body.
type RichTextProblem string

const (
	RichTextOK      RichTextProblem = ""
	RichTextTooLong RichTextProblem = "too_long"
	RichTextEmpty   RichTextProblem = "required"
)

// CleanRichText validates and sanitizes one note: raw over MaxRichTextBytes
// or a plain-text rendering over maxRunes is RichTextTooLong; a body with no
// text (and no hr) is RichTextEmpty and comes back "". Otherwise it returns
// the value to store. Does not trim plain text (legacy behavior); sanitized
// HTML is trimmed.
func CleanRichText(raw string, maxRunes int) (string, RichTextProblem) {
	if len(raw) > MaxRichTextBytes {
		return "", RichTextTooLong
	}
	clean := SanitizeRichText(raw)
	if RichTextIsEmpty(clean) {
		return "", RichTextEmpty
	}
	if maxRunes > 0 && utf8.RuneCountInString(HTMLToText(clean)) > maxRunes {
		return clean, RichTextTooLong
	}
	return clean, RichTextOK
}

// MentionIDsFromHTML lists the data-mention user ids of the editor's mention
// spans, each once, in document order.
func MentionIDsFromHTML(s string) []uint {
	if !strings.Contains(s, "data-mention") {
		return nil
	}
	var ids []uint
	seen := map[uint]bool{}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return ids
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		for hasAttr {
			var k, v []byte
			k, v, hasAttr = z.TagAttr()
			if string(name) == "span" && string(k) == "data-mention" {
				if n, err := strconv.ParseUint(string(v), 10, 32); err == nil && n > 0 && !seen[uint(n)] {
					seen[uint(n)] = true
					ids = append(ids, uint(n))
				}
			}
		}
	}
}

var blockTags = map[string]bool{
	"p": true, "div": true, "ul": true, "ol": true, "li": true, "blockquote": true,
	"pre": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"br": true, "hr": true, "tr": true, "table": true,
}

type listCtx struct {
	ordered bool
	n       int
}

// HTMLToText is the plain-text view of a note: block elements become
// newlines, list items get "- " or "N. " prefixes (indented two spaces per
// nesting level), entities are decoded and whitespace is collapsed. A value
// with no "<" is plain text and passes through unchanged.
func HTMLToText(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	var lists []listCtx
	pre, skip := 0, 0
	pending := "" // an <li>'s bullet, written once the item has text
	atLineStart := func() bool { return b.Len() == 0 || strings.HasSuffix(b.String(), "\n") }
	newline := func() {
		pending = ""
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
	}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.TextToken:
			if skip > 0 {
				continue
			}
			t := string(z.Text())
			if pre == 0 {
				t = collapseSpaces(t)
				if atLineStart() {
					t = strings.TrimLeft(t, " ")
				}
			}
			if pending != "" && strings.TrimSpace(t) != "" {
				b.WriteString(pending)
				pending = ""
			}
			b.WriteString(t)
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			nameB, _ := z.TagName()
			name := string(nameB)
			start := tt != html.EndTagToken
			switch name {
			case "script", "style":
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			case "pre":
				if start {
					pre++
				} else if pre > 0 {
					pre--
				}
			case "ul", "ol":
				if start {
					lists = append(lists, listCtx{ordered: name == "ol"})
				} else if len(lists) > 0 {
					lists = lists[:len(lists)-1]
				}
			}
			if skip > 0 {
				continue
			}
			if !blockTags[name] {
				continue
			}
			newline()
			if name == "hr" && start {
				b.WriteString("---\n")
			}
			if name == "li" && start {
				prefix := "- "
				indent := ""
				if len(lists) > 0 {
					l := &lists[len(lists)-1]
					l.n++
					if l.ordered {
						prefix = strconv.Itoa(l.n) + ". "
					}
					indent = strings.Repeat("  ", len(lists)-1)
				}
				pending = indent + prefix
			}
		}
	}
	lines := strings.Split(b.String(), "\n")
	out := lines[:0]
	for _, ln := range lines {
		ln = strings.TrimRight(ln, " \t\r")
		if strings.TrimSpace(ln) == "" {
			continue
		}
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func collapseSpaces(t string) string {
	var b strings.Builder
	space := false
	for _, r := range t {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == ' ' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

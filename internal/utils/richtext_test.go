package utils

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeRichText_Vectors(t *testing.T) {
	cases := []struct {
		name, in string
		banned   []string
	}{
		{"script", `<p>hi</p><script>alert(1)</script>`, []string{"script", "alert"}},
		{"img onerror", `<img src=x onerror=alert(1)>ok`, []string{"img", "onerror", "alert"}},
		{"javascript href", `<a href="javascript:alert(1)">x</a>`, []string{"javascript", "href"}},
		{"mixed case javascript", `<a href="JaVaScRiPt:alert(1)">x</a>`, []string{"javascript", "href"}},
		{"entity javascript", `<a href="&#106;avascript:alert(1)">x</a>`, []string{"javascript", "href"}},
		{"tab javascript", "<a href=\"java\tscript:alert(1)\">x</a>", []string{"script:", "href"}},
		{"data href", `<a href="data:text/html;base64,PHNjcmlwdD4=">x</a>`, []string{"data:", "href"}},
		{"vbscript", `<a href="vbscript:x">x</a>`, []string{"vbscript"}},
		{"relative href", `<a href="/admin">x</a>`, []string{"href"}},
		{"style attr", `<p style="background:url(javascript:alert(1))">x</p>`, []string{"style", "javascript"}},
		{"class and id", `<p class="a" id="b" onclick="x()">x</p>`, []string{"class", "id=", "onclick"}},
		{"svg", `<svg onload=alert(1)><circle/></svg>t`, []string{"svg", "onload"}},
		{"iframe", `<iframe src="https://evil"></iframe>t`, []string{"iframe", "evil"}},
		{"style element", `<style>body{display:none}</style>t`, []string{"style", "display"}},
		{"nested malformed", `<p><b><i>x</p></b><scr<script>ipt>alert(1)</script>`, []string{"<script", "alert(1)<"}},
		{"unclosed", `<a href="https://x.com" onmouseover="x()`, []string{"onmouseover"}},
		{"upper case tags", `<SCRIPT>alert(1)</SCRIPT><IMG SRC=x ONERROR=y>`, []string{"script", "img", "onerror"}},
		{"span bad mention", `<span data-mention="1 onclick=x" onclick="y">@a</span>`, []string{"data-mention", "onclick"}},
		{"span non-digit mention", `<span data-mention="abc">@a</span>`, []string{"data-mention"}},
		{"object embed", `<object data="x"></object><embed src="y">t`, []string{"object", "embed"}},
		{"form", `<form action="x"><input name=a></form>t`, []string{"form", "input"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := SanitizeRichText(c.in)
			for _, b := range c.banned {
				assert.NotContains(t, strings.ToLower(out), strings.ToLower(b), "output: %s", out)
			}
			assert.Equal(t, out, SanitizeRichText(out), "idempotent")
		})
	}
}

func TestSanitizeRichText_KeepsAllowList(t *testing.T) {
	in := `<p>a <strong>b</strong> <b>b</b> <em>c</em> <i>c</i> <u>d</u> <s>e</s> <strike>e</strike> <code>f</code></p>` +
		`<ul><li>1</li></ul><ol><li>2</li></ol><blockquote>q</blockquote><pre>p</pre><h2>h</h2><h3>h</h3><hr><p>x<br>y</p>`
	assert.Equal(t, in, SanitizeRichText(in))
}

func TestSanitizeRichText_Links(t *testing.T) {
	out := SanitizeRichText(`<a href="https://x.com/a?b=1&c=2" target="_self" rel="x" onclick="y">go</a>`)
	assert.Equal(t, `<a href="https://x.com/a?b=1&amp;c=2" target="_blank" rel="noopener noreferrer nofollow">go</a>`, out)
	for _, href := range []string{"http://x.com", "mailto:a@b.co", "tel:+66123"} {
		out := SanitizeRichText(`<a href="` + href + `">x</a>`)
		assert.Contains(t, out, `href="`+href+`"`)
		assert.Contains(t, out, `target="_blank" rel="noopener noreferrer nofollow"`)
		assert.Equal(t, out, SanitizeRichText(out))
	}
}

func TestSanitizeRichText_Mentions(t *testing.T) {
	out := SanitizeRichText(`<p><span data-mention="42" class="m">@Ann Lee</span> hi</p>`)
	assert.Equal(t, `<p><span data-mention="42">@Ann Lee</span> hi</p>`, out)
	assert.Equal(t, []uint{42}, MentionIDsFromHTML(out))
	assert.Equal(t, []uint{3, 5}, MentionIDsFromHTML(`<span data-mention="3">@a</span><span data-mention="5">@b</span><span data-mention="3">@a</span><span data-mention="0">x</span><span data-mention="z">x</span>`))
	assert.Nil(t, MentionIDsFromHTML("plain @Ann"))
}

func TestSanitizeRichText_PlainPassthrough(t *testing.T) {
	for _, s := range []string{"", "plain", "line1\nline2\n\n  indented", "AT&T & co > 3", "สวัสดี @Ann Lee", "&lt;b&gt; literal"} {
		assert.Equal(t, s, SanitizeRichText(s))
	}
	// A "<" that isn't markup is escaped so the value stays valid HTML.
	out := SanitizeRichText("a < b")
	assert.Equal(t, "a &lt; b", out)
	assert.Equal(t, out, SanitizeRichText(out))
}

func TestSanitizeRichText_Huge(t *testing.T) {
	in := strings.Repeat("<p><b>x</b><script>a</script></p>", 5000)
	out := SanitizeRichText(in)
	assert.NotContains(t, out, "script")
	assert.Equal(t, out, SanitizeRichText(out))
	deep := strings.Repeat("<b>", 3000) + "x"
	assert.Contains(t, SanitizeRichText(deep), "x")
}

func TestRichTextIsEmpty(t *testing.T) {
	for _, s := range []string{"", "  ", "\n", "<p></p>", "<p><br></p>", "<p> </p><p>&nbsp;</p>", "<ul><li></li></ul>", "<script>x</script>"} {
		assert.True(t, RichTextIsEmpty(s), "%q", s)
	}
	for _, s := range []string{"x", "<p>x</p>", "<hr>", "<p><span data-mention=\"1\">@a</span></p>"} {
		assert.False(t, RichTextIsEmpty(s), "%q", s)
	}
}

func TestCleanRichText(t *testing.T) {
	out, p := CleanRichText("<p>hi<script>x</script></p>", 10)
	assert.Equal(t, RichTextOK, p)
	assert.Equal(t, "<p>hi</p>", out)
	_, p = CleanRichText("<p><br></p>", 10)
	assert.Equal(t, RichTextEmpty, p)
	// Length is the plain-text rendering, not the markup.
	_, p = CleanRichText("<p><strong>abcde</strong></p>", 5)
	assert.Equal(t, RichTextOK, p)
	_, p = CleanRichText("<p><strong>abcdef</strong></p>", 5)
	assert.Equal(t, RichTextTooLong, p)
	// Raw cap.
	_, p = CleanRichText("<p>"+strings.Repeat("a", MaxRichTextBytes)+"</p>", 0)
	assert.Equal(t, RichTextTooLong, p)
	_, p = CleanRichText(strings.Repeat("a", MaxRichTextBytes+1), 0)
	assert.Equal(t, RichTextTooLong, p)
}

func TestHTMLToText(t *testing.T) {
	cases := map[string]string{
		"plain\nstays  as is": "plain\nstays  as is",
		"AT&amp;T":            "AT&amp;T",
		"<p>a</p><p>b</p>":    "a\nb",
		"<p>a<br>b</p>":       "a\nb",
		"<p>Tom &amp; Jerry &lt;3 &#39;x&#39;</p>":           "Tom & Jerry <3 'x'",
		"<p>  lots   of\n space  </p>":                       "lots of space",
		"<ul><li>one</li><li>two</li></ul>":                  "- one\n- two",
		"<ol><li>one</li><li>two</li></ol><p>x</p>":          "1. one\n2. two\nx",
		"<ul><li>a<ul><li>b</li></ul></li></ul>":             "- a\n  - b",
		"<h2>Title</h2><p>x <b>bold</b> <i>it</i></p>":       "Title\nx bold it",
		"<p>a</p><hr><p>b</p>":                               "a\n---\nb",
		"<blockquote>q</blockquote>":                         "q",
		"<p><span data-mention=\"1\">@Ann Lee</span> hi</p>": "@Ann Lee hi",
		"<script>x()</script><p>t</p>":                       "t",
		"<ul><li></li></ul><p>t</p>":                         "t",
		"<pre>a\n  b</pre>":                                  "a\n  b",
		"<p>a</p>\n\n\n<p>b</p>":                             "a\nb",
	}
	for in, want := range cases {
		assert.Equal(t, want, HTMLToText(in), "%q", in)
	}
}

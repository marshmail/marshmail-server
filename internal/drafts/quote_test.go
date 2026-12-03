package drafts

import (
	"strings"
	"testing"
	"time"

	"github.com/silopost/silo-server/internal/mail"
)

func TestVerbatimQuote(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		// A table layout written on one line keeps its structure.
		"table": {
			`<table width="600" style="background:#f4f4f4"><tbody><tr><td style="color:#333">Order <b>#12</b></td><td><img src="cid:logo@x"></td></tr></tbody></table>`,
			`<table width="600" style="background:#f4f4f4"><tbody><tr><td style="color:#333">Order <b>#12</b></td><td><img src="cid:logo@x"/></td></tr></tbody></table>`,
		},
		// A stray end tag cannot close the element the quote is wrapped in.
		"stray end tags": {`<p>a</p></blockquote></div><p>b</p>`, `<p>a</p><p>b</p>`},
		// An element left open is closed at the end of the quote.
		"unclosed": {`<div><table><tr><td>x`, `<div><table><tbody><tr><td>x</td></tr></tbody></table></div>`},
		"style": {
			`<style>body{margin:0}td,.x p{color:red}@media (max-width:600px){html body .m{width:100%}}@font-face{font-family:F;src:url("https://f/x.woff")}@charset "utf-8";</style><p>x</p>`,
			`<style>.silo_quote{margin:0}.silo_quote td,.silo_quote .x p{color:red}@media (max-width:600px){.silo_quote .m{width:100%}}@font-face{font-family:F;src:url("https://f/x.woff")}</style><p>x</p>`,
		},
		"surrounding whitespace": {"\n <p>x</p>\n\n\n", `<p>x</p>`},
		"nested style":           {`<div><style>a{color:red}</style></div>`, `<div><style>.silo_quote a{color:red}</style></div>`},
	} {
		if got := verbatimQuote(c.in); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

func TestScopeSelectors(t *testing.T) {
	for in, want := range map[string]string{
		"body":                       ".silo_quote",
		"html, body":                 ".silo_quote,.silo_quote",
		":root td":                   ".silo_quote td",
		`a[title="x,y"], p:is(b, i)`: `.silo_quote a[title="x,y"],.silo_quote p:is(b, i)`,
		"#outlook a":                 ".silo_quote #outlook a",
		"*":                          ".silo_quote *",
	} {
		if got := scopeSelectors(in); got != want {
			t.Errorf("scopeSelectors(%q) = %q, want %q", in, got, want)
		}
	}
	if got := scopeCSS(`p{content:"}"} q{x:y`); got != `.silo_quote p{content:"}"}.silo_quote q{x:y}` {
		t.Errorf("strings and an unclosed block: %q", got)
	}
}

func TestPrefillMarksVerbatimQuotes(t *testing.T) {
	o := &original{
		subject: "Order",
		from:    mail.Address{Name: "Shop", Email: "shop@x.test"},
		to:      []mail.Address{{Email: "me@x.test"}},
		date:    time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
	const head = `<p></p><p>On Wed, 2 Dec 2026 at 00:00, Shop &lt;shop@x.test&gt; wrote:</p>`
	for _, c := range []struct {
		mode     string
		verbatim bool
		want     string
	}{
		{ModeReply, true, head + `<blockquote class="silo_quote" style="` + quoteStyle + `"><table></table></blockquote>`},
		{ModeReplyAll, false, head + `<blockquote><table></table></blockquote>`},
		{ModeForward, true, `<div class="silo_quote"><table></table></div>`},
		{ModeForward, false, `To: me@x.test</p><table></table>`},
	} {
		f := prefill(c.mode, "me@x.test", o, "<table></table>", c.verbatim)
		if !strings.HasSuffix(f.BodyHTML, c.want) {
			t.Errorf("%s verbatim=%v: %s", c.mode, c.verbatim, f.BodyHTML)
		}
		if c.mode == ModeForward && !strings.HasPrefix(f.BodyHTML, "<p></p><p>---------- Forwarded message ---------<br>From: Wed, 2 Dec 2026 at 00:00, Shop") {
			t.Errorf("forward header: %s", f.BodyHTML)
		}
	}
}

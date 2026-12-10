package drafts

import (
	"context"
	"io"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/marshmail/marshmail-server/internal/mail"
	"github.com/marshmail/marshmail-server/internal/mailview"
)

// origAttachment is an attachment of the replied or forwarded message.
type origAttachment struct {
	id                    int64
	filename, contentType string
	size                  int64
	inline                bool
	cid                   string
	sha                   []byte
}

// prefillContent is what a reply or forward takes from the original: the
// quoted HTML, the attachments to copy to the draft and the warnings.
type prefillContent struct {
	quote string
	// verbatim: quote is the HTML of an HTML original (verbatimQuote), not
	// text turned into paragraphs.
	verbatim bool
	copies   []origAttachment
	warnings []string
}

func (s *Service) originalAttachments(ctx context.Context, id int64) ([]origAttachment, error) {
	rows, err := s.o.Pool.Query(ctx, `
SELECT id, filename, content_type, size_bytes, is_inline, COALESCE(content_id, ''), blob_sha256
FROM attachments WHERE message_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (origAttachment, error) {
		var a origAttachment
		err := r.Scan(&a.id, &a.filename, &a.contentType, &a.size, &a.inline, &a.cid, &a.sha)
		return a, err
	})
}

// prepare builds the quote of a reply or forward (plan 3.8; the same for
// every client) and picks the attachments it carries:
//
//   - a body not in the mirror yet (body_state headers or deferred) is
//     downloaded first, waiting up to PrefillWait; when that fails the quote
//     is the snippet and the draft carries WarnQuoteUnavailable;
//   - a message with HTML is quoted as its sanitised HTML (like Gmail; see
//     verbatimQuote), else its text is escaped into paragraphs;
//   - inline pictures the quoted HTML shows (cid:) are copied to the draft
//     with their Content-ID, so the quote keeps them when it is sent; a
//     picture that cannot be copied is dropped from the quote;
//   - a forward also copies the other attachments (WarnAttachmentsUnavailable
//     for parts that could not be downloaded, WarnAttachmentsTooLarge for
//     those over the attachment limit, counted together).
func (s *Service) prepare(ctx context.Context, userID, id int64, mode string, o *original) (*prefillContent, error) {
	pc := &prefillContent{}
	atts, err := s.originalAttachments(ctx, id)
	if err != nil {
		return nil, err
	}
	forward := mode == ModeForward
	missing := false
	for _, a := range atts {
		if a.sha == nil && (forward || a.inline) {
			missing = true
		}
	}
	local := o.bodyState == "local" || o.draftHTML != nil
	notMirrored := o.bodyState == "headers" || o.bodyState == "deferred"
	var htmlPart string
	if !local && s.o.OpenRaw != nil && (notMirrored || o.hasHTML || missing) {
		fctx, cancel := context.WithTimeout(ctx, PrefillWait)
		rc, err := s.o.OpenRaw(fctx, userID, id)
		if err == nil {
			raw, rerr := io.ReadAll(io.LimitReader(rc, 64<<20))
			_ = rc.Close()
			if rerr == nil {
				htmlPart, _ = mailview.ExtractBodies(raw)
			}
		} else {
			s.log.Info("original not available for the quote", "message", id, "error", err)
		}
		cancel()
		if notMirrored || missing {
			// The download stored the body and the attachment bytes.
			if err := s.o.Pool.QueryRow(ctx, `SELECT body_text, body_state, snippet, has_html FROM messages WHERE id = $1`, id).
				Scan(&o.bodyText, &o.bodyState, &o.snippet, &o.hasHTML); err != nil {
				return nil, err
			}
			if atts, err = s.originalAttachments(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	if local && o.draftHTML != nil {
		htmlPart = *o.draftHTML
	}

	limit := s.o.MaxUploadBytes
	var total int64
	tooLarge, unavailable := false, false
	take := func(a origAttachment) bool {
		if a.sha == nil {
			unavailable = true
			return false
		}
		if limit > 0 && total+a.size > limit {
			tooLarge = true
			return false
		}
		total += a.size
		pc.copies = append(pc.copies, a)
		return true
	}

	if strings.TrimSpace(htmlPart) != "" {
		byCID := map[string]origAttachment{}
		for _, a := range atts {
			if a.cid != "" {
				byCID[strings.ToLower(a.cid)] = a
			}
		}
		copied := map[string]bool{}
		pc.quote = mailview.SanitizeHTML(htmlPart, func(cid string) string {
			key := strings.ToLower(cid)
			a, ok := byCID[key]
			if !ok {
				return ""
			}
			a.inline = true // shown by the quote: copied with its Content-ID
			if !copied[key] {
				if !take(a) {
					return ""
				}
				copied[key] = true
			}
			return "cid:" + a.cid
		})
		pc.quote, pc.verbatim = verbatimQuote(pc.quote), true
		if forward {
			for _, a := range atts {
				if !a.inline && !copied[strings.ToLower(a.cid)] {
					take(a)
				}
			}
		}
	} else {
		text := o.bodyText
		if text == "" && (o.bodyState == "headers" || o.bodyState == "deferred") {
			text = o.snippet
			pc.warnings = append(pc.warnings, WarnQuoteUnavailable)
		}
		pc.quote = mail.TextToHTML(text)
		if forward {
			for _, a := range atts {
				if !a.inline {
					take(a)
				}
			}
		}
	}
	if forward && unavailable {
		pc.warnings = append(pc.warnings, WarnAttachmentsUnavailable)
	}
	if tooLarge {
		pc.warnings = append(pc.warnings, WarnAttachmentsTooLarge)
	}
	return pc, nil
}

// copyAttachments pins copies of the original's attachments to a new draft:
// new attachments rows (uploads of the draft, empty part_path) sharing the blob,
// whose ref_count grows (and which becomes local: a draft is worth keeping).
// It returns their ids.
func copyAttachments(ctx context.Context, tx pgx.Tx, userID, msgID int64, l []origAttachment) ([]int64, error) {
	ids := []int64{}
	for _, a := range l {
		if _, err := tx.Exec(ctx, `UPDATE blobs SET ref_count = ref_count + 1, kind = 'local' WHERE sha256 = $1`, a.sha); err != nil {
			return nil, err
		}
		var cid *string
		if a.cid != "" && a.inline {
			cid = &a.cid
		}
		var id int64
		if err := tx.QueryRow(ctx, `
INSERT INTO attachments (message_id, user_id, blob_sha256, filename, content_type, size_bytes, part_path, is_inline, content_id)
VALUES ($1, $2, $3, $4, $5, $6, '', $7, $8) RETURNING id`, msgID, userID, a.sha, a.filename, a.contentType, a.size,
			cid != nil, cid).Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// quoteClass marks the quote of an HTML original in a prefilled body (like
// Gmail's gmail_quote): marshmail-web shows such a quote as is, in a sandboxed
// frame, and saves it back unchanged. quoteStyle draws a reply's quote for
// mail clients that know nothing of the class.
// Quotes written before the rename from Silopost carry the class silo_quote; the
// server never reads the class, so recognising both is up to the clients.
const (
	quoteClass = "marshmail_quote"
	quoteStyle = "margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"
)

// verbatimQuote prepares the sanitised HTML of an original for its place in
// the element marked quoteClass. The HTML is balanced, so that a stray end
// tag cannot close that element and leave the rest of the quote outside it,
// and an element left open cannot swallow what follows. Its style sheets are
// scoped to the element (scopeCSS): in the sent message they would otherwise
// restyle the reply too. Whitespace around it, which editors drop, is trimmed.
func verbatimQuote(sanitized string) string {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(sanitized), ctx)
	if err != nil { // only read errors, which a string reader does not have
		return ""
	}
	var b strings.Builder
	for _, n := range nodes {
		var styles []*html.Node
		if isStyle(n) {
			styles = append(styles, n)
		}
		for d := range n.Descendants() {
			if isStyle(d) {
				styles = append(styles, d)
			}
		}
		for _, st := range styles {
			var css strings.Builder
			for c := st.FirstChild; c != nil; c = st.FirstChild {
				css.WriteString(c.Data)
				st.RemoveChild(c)
			}
			st.AppendChild(&html.Node{Type: html.TextNode, Data: scopeCSS(css.String())})
		}
		_ = html.Render(&b, n) // a strings.Builder does not fail
	}
	return strings.TrimSpace(b.String())
}

func isStyle(n *html.Node) bool { return n.Type == html.ElementNode && n.DataAtom == atom.Style }

// scopeCSS limits a style sheet of a quote to the element marked quoteClass:
// every selector is prefixed with its class, and html, body and :root at the
// start of a selector stand for that element itself. Rules inside @media,
// @supports, @container, @layer and @document are scoped too; other blocks
// (@font-face, @keyframes, @page) are kept as they are, statements such as
// @charset and @namespace are dropped.
func scopeCSS(css string) string {
	var b strings.Builder
	scopeRules(&b, css)
	return b.String()
}

func scopeRules(b *strings.Builder, css string) {
	for {
		i := indexOutsideStrings(css, "{;}")
		if i < 0 {
			return // nothing, or a prelude without a block
		}
		prelude := strings.TrimSpace(css[:i])
		if css[i] != '{' { // a statement or a stray brace
			css = css[i+1:]
			continue
		}
		body := css[i+1:]
		end := closingBrace(body)
		if end < 0 {
			end = len(body)
			css = ""
		} else {
			css = body[end+1:]
		}
		body = body[:end]
		switch {
		case strings.HasPrefix(prelude, "@"):
			name := strings.ToLower(prelude)
			if j := strings.IndexFunc(name, func(r rune) bool { return r == '(' || unicode.IsSpace(r) }); j >= 0 {
				name = name[:j]
			}
			b.WriteString(prelude + "{")
			switch name {
			case "@media", "@supports", "@container", "@layer", "@document", "@-moz-document":
				scopeRules(b, body)
			default:
				b.WriteString(body)
			}
			b.WriteString("}")
		case prelude != "":
			b.WriteString(scopeSelectors(prelude) + "{" + body + "}")
		}
	}
}

// scopeSelectors prefixes each selector of a comma separated list.
func scopeSelectors(list string) string {
	var out []string
	depth, start := 0, 0
	for i := 0; i <= len(list); i++ {
		if i < len(list) {
			switch c := list[i]; c {
			case '(', '[':
				depth++
				continue
			case ')', ']':
				depth--
				continue
			case '"', '\'':
				if n := strings.IndexByte(list[i+1:], c); n >= 0 {
					i += n + 1
				}
				continue
			case ',':
				if depth > 0 {
					continue
				}
			default:
				continue
			}
		}
		parts := strings.Fields(list[start:i])
		for len(parts) > 0 && (strings.EqualFold(parts[0], "html") || strings.EqualFold(parts[0], "body") || parts[0] == ":root") {
			parts = parts[1:]
		}
		out = append(out, strings.Join(append([]string{"." + quoteClass}, parts...), " "))
		start = i + 1
	}
	return strings.Join(out, ",")
}

// indexOutsideStrings is strings.IndexAny that skips quoted strings.
func indexOutsideStrings(s, chars string) int {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			n := strings.IndexByte(s[i+1:], c)
			if n < 0 {
				return -1
			}
			i += n + 1
		case strings.IndexByte(chars, c) >= 0:
			return i
		}
	}
	return -1
}

// closingBrace returns the index of the brace that closes the block whose
// content starts s, or -1.
func closingBrace(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		j := indexOutsideStrings(s[i:], "{}")
		if j < 0 {
			return -1
		}
		i += j
		switch {
		case s[i] == '{':
			depth++
		case depth == 0:
			return i
		default:
			depth--
		}
	}
	return -1
}

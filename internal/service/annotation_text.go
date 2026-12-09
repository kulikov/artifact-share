package service

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var annotationSkipped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Textarea: true,
}

var annotationBlocks = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Br: true, atom.Caption: true,
	atom.Dd: true, atom.Details: true, atom.Dialog: true, atom.Div: true, atom.Dl: true, atom.Dt: true,
	atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Form: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Header: true, atom.Hr: true, atom.Li: true, atom.Main: true, atom.Nav: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Section: true, atom.Summary: true, atom.Table: true, atom.Tbody: true, atom.Td: true,
	atom.Tfoot: true, atom.Th: true, atom.Thead: true, atom.Tr: true, atom.Ul: true,
}

type annotationSource struct {
	static string
	script string
}

func parseAnnotationSource(document string) *annotationSource {
	doc, err := html.Parse(strings.NewReader(document))
	if err != nil {
		return &annotationSource{}
	}

	var static, script strings.Builder
	if body := findBody(doc); body != nil {
		writeAnnotationText(&static, body)
	}
	writeScriptText(&script, doc, false)
	return &annotationSource{static: collapseAnnotationSpace(static.String(), true), script: script.String()}
}

func (src *annotationSource) contains(quote string) bool {
	return strings.Contains(src.static, quote) || strings.Contains(src.script, quote)
}

func annotationFragmentText(fragment string, trim bool) string {
	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return collapseAnnotationSpace(fragment, trim)
	}

	var b strings.Builder
	for _, n := range nodes {
		writeAnnotationText(&b, n)
	}
	return collapseAnnotationSpace(b.String(), trim)
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == atom.Body {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if body := findBody(c); body != nil {
			return body
		}
	}
	return nil
}

func writeScriptText(b *strings.Builder, n *html.Node, inside bool) {
	if n.Type == html.TextNode && inside {
		b.WriteString(n.Data)
		b.WriteByte('\n')
		return
	}
	if n.Type == html.ElementNode && (n.DataAtom == atom.Script || n.DataAtom == atom.Template) {
		inside = true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeScriptText(b, c, inside)
	}
}

func writeAnnotationText(b *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type == html.ElementNode && annotationSkipped[n.DataAtom] {
		return
	}

	block := n.Type == html.ElementNode && annotationBlocks[n.DataAtom]
	if block {
		b.WriteByte(' ')
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeAnnotationText(b, c)
	}
	if block {
		b.WriteByte(' ')
	}
}

func collapseAnnotationSpace(s string, trim bool) string {
	var b strings.Builder
	b.Grow(len(s))

	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v', '\u00a0':
			space = true
			continue
		}
		if space && (b.Len() > 0 || !trim) {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	if space && !trim {
		b.WriteByte(' ')
	}
	return b.String()
}

func annotationOccurrences(text, quote string) []int {
	if quote == "" {
		return nil
	}

	var occurrences []int
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], quote)
		if i < 0 {
			break
		}
		at := from + i
		occurrences = append(occurrences, at)

		_, size := utf8.DecodeRuneInString(text[at:])
		from = at + size
	}
	return occurrences
}

func annotationFits(text string, at, end int, prefix, suffix string) bool {
	return strings.HasSuffix(strings.TrimRight(text[:at], " "), strings.TrimRight(prefix, " ")) &&
		strings.HasPrefix(strings.TrimLeft(text[end:], " "), strings.TrimLeft(suffix, " "))
}

func annotationContext(text string, at, end int) (prefix, suffix string, position int) {
	return lastRunes(text[:at], maxAnnotationContextChars), firstRunes(text[end:], maxAnnotationContextChars), utf16Len(text[:at])
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

func lastRunes(s string, n int) string {
	i := len(s)
	for k := 0; k < n && i > 0; k++ {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
	}
	return s[i:]
}

func firstRunes(s string, n int) string {
	i := 0
	for k := 0; k < n && i < len(s); k++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}

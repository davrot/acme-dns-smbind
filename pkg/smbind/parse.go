package smbind

import (
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

var recordID = regexp.MustCompile(`[?&]i=(\d+)`)

// ParseZones extracts the zone rows from the HTML of the Zones menu page
// (zonelist.php). It locates the table with the "Name"/"Serial"/"Valid"
// header row and reads one Zone per data row.
func ParseZones(page string) []Zone {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return nil
	}
	var zones []Zone
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "table" {
			if z, ok := parseZoneTable(n); ok {
				zones = append(zones, z...)
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(doc)
	return zones
}

func parseZoneTable(t *html.Node) ([]Zone, bool) {
	// Header row must contain Name, Serial and Valid.
	var headers []string
	for _, tr := range rowsOf(t) {
		for tc := tr.FirstChild; tc != nil; tc = tc.NextSibling {
			if tc.Type == html.ElementNode && tc.Data == "th" {
				headers = append(headers, strings.ToLower(strings.TrimSpace(cellText(tc))))
			}
		}
		if len(headers) > 0 {
			break
		}
	}
	colName, colValid := -1, -1
	for i, h := range headers {
		switch h {
		case "name":
			colName = i
		case "valid":
			colValid = i
		}
	}
	if colName < 0 || colValid < 0 {
		return nil, false
	}

	var zones []Zone
	for _, tr := range rowsOf(t) {
		var cells []*html.Node
		var firstLink, deleteLink string
		for tc := tr.FirstChild; tc != nil; tc = tc.NextSibling {
			if tc.Type != html.ElementNode || tc.Data != "td" {
				continue
			}
			cells = append(cells, tc)
			if firstLink == "" {
				firstLink = firstHref(tc)
			}
			if h := firstHref(tc); strings.Contains(h, "deletezone.php") {
				deleteLink = h
			}
		}
		if len(cells) <= colValid {
			continue
		}
		name := strings.TrimSpace(cellText(cells[colName]))
		if name == "" || strings.EqualFold(name, "Name") {
			continue
		}
		z := Zone{Name: name, CanModify: deleteLink != ""}
		if m := recordID.FindStringSubmatch(firstLink); m != nil {
			z.ID, _ = strconv.Atoi(m[1])
		}
		z.Valid = imgAltOf(cells[colValid]) == "YES"
		zones = append(zones, z)
	}
	return zones, true
}

// imgAltOf returns the ALT attribute of the first <img> under n, "" if none.
func imgAltOf(n *html.Node) string {
	var alt string
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if alt != "" {
			return
		}
		if x.Type == html.ElementNode && x.Data == "img" {
			for _, a := range x.Attr {
				if strings.EqualFold(a.Key, "alt") {
					alt = a.Val
					return
				}
			}
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return alt
}

// rowsOf returns all <tr> rows of a table, descending into
// (parser-inserted) tbody/thead/tfoot wrappers.
func rowsOf(t *html.Node) []*html.Node {
	var rows []*html.Node
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		switch n.Data {
		case "tr":
			rows = append(rows, n)
			return
		case "table", "tbody", "thead", "tfoot":
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
		}
	}
	visit(t)
	return rows
}

// cellText returns the concatenated text of a node's subtree.
func cellText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// firstHref returns the href attribute of the first anchor under n,
// or "" if there is none.
func firstHref(n *html.Node) string {
	var found string
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if found != "" {
			return
		}
		if x.Type == html.ElementNode && x.Data == "a" {
			for _, a := range x.Attr {
				if a.Key == "href" {
					found = a.Val
					return
				}
			}
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return found
}

// ParseLoginCheck reports whether body still contains the login form,
// i.e. the session is not authenticated.
func ParseLoginCheck(body string) bool {
	r, err := html.Parse(strings.NewReader(body))
	if err != nil {
		// Fall back to a plain-text check on unparseable input.
		return strings.Contains(body, `name="login"`)
	}
	found := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found {
			return
		}
		if n.Type == html.ElementNode && n.Data == "form" {
			for _, a := range n.Attr {
				if a.Key == "name" && a.Val == "login" {
					found = true
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(r)
	return found
}

// A step's target: how the element a person acted on is named, by its
// window, containers, row and id, and how many elements that names.

package desktop

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

var (
	// containerRoles are the roles of the elements a target names as its
	// containers, when they have a name.
	containerRoles = map[string]bool{"dialog": true, "table": true, "grid": true, "list": true, "listbox": true,
		"tree": true, "tabpanel": true, "group": true, "form": true, "region": true, "window": true, "frame": true}
	// buttonRoles are the roles of what a row holds to act on it, as its
	// Edit and Delete, whose words every row shares. A link is not one: a
	// row's link is often its title, as a card's product name.
	buttonRoles = map[string]bool{"button": true, "menuitem": true}
)

const (
	// maxRowTexts is the most texts a pick keeps of its row.
	maxRowTexts = 6
	// maxNear is the most neighbours a target keeps, and maxOwnText how
	// much of its own words, or of a neighbour's.
	maxNear    = 3
	maxOwnText = 80
)

// targetOf is the target a step carries for the last element of chain, in
// window w: its role and name, the texts of the row it is in, its named
// containers, outermost first, its id when it has one, and the label and
// placeholder its reader gave, two other ways to find it.
func targetOf(w Window, chain []*Element) protocol.Target {
	el := chain[len(chain)-1]
	t := protocol.Target{Window: windowName(w), App: w.App, Role: el.Role, Name: el.Name, ID: strings.TrimSpace(el.ID),
		Label: strings.TrimSpace(el.Label), Placeholder: strings.TrimSpace(el.Placeholder)}
	up := chain[1 : len(chain)-1]
	// A page's containers are those within it: the browser's own frame
	// around the page is named after the browser.
	if i := slices.IndexFunc(up, func(a *Element) bool { return a.Role == "document" }); i >= 0 {
		up = up[i+1:]
	}
	for _, a := range up {
		switch {
		case rowRoles[a.Role] && t.Row == nil:
			t.Row = rowTexts(a, el)
		case containerRoles[a.Role] && strings.TrimSpace(a.Name) != "":
			t.In = append(t.In, protocol.Container{Role: a.Role, Name: a.Name})
		}
	}
	return t
}

// pageOf is the address of the browser page an element is in, from the
// page's own element, which a browser gives its address as its value: its
// scheme, host and path, as a query or a fragment may hold a session's
// values; "" outside a browser, or for a page that is not on the web or
// a file, as a browser's own new tab is.
func pageOf(w Window, chain []*Element) string {
	if !browsers[nameKey(w.App)] {
		return ""
	}
	i := slices.IndexFunc(chain, func(e *Element) bool { return e.Role == "document" })
	if i < 0 {
		return ""
	}
	u, err := url.Parse(chain[i].Value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file" {
		return ""
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}

// morePages is Edge's count of a window's other pages in its title, such
// as " and 4 more pages".
var morePages = regexp.MustCompile(` and \d+ more pages?`)

// windowName is window w's name as a step carries it: a browser's by its
// page's title alone, as the rest of a browser's title (its name, the
// profile, a count of other pages) differs from one computer, and one
// run, to another. Any other's whole title, but for a document marked
// unsaved with a leading "*": that mark goes, and, when the title ends
// with its app's name after " - ", so does the document's part before it
// ("*m - Notepad" is "Notepad"), as an unsaved document's name comes from
// text typed or restored and changes as the person types. A saved
// document's name ("notes.txt - Notepad") stays, as it tells one open
// document from another. The runner finds a window whose title holds the
// name, so the app's part still finds the app's window.
func windowName(w Window) string {
	if !browsers[nameKey(w.App)] {
		title, unsaved := strings.CutPrefix(strings.TrimSpace(w.Title), "*")
		if !unsaved {
			return w.Title
		}
		title = strings.TrimSpace(title)
		if i := strings.LastIndex(title, " - "); i >= 0 && namesApp(title[i+3:], w.App) {
			return strings.TrimSpace(title[i+3:])
		}
		return title
	}
	page, _, _ := strings.Cut(w.Title, " - ")
	return strings.TrimSpace(morePages.ReplaceAllString(page, ""))
}

// namesApp reports whether part of a window's title names its app, whose
// process is named app: one holds the other, as a person reads names, as
// "Excel" for EXCEL or "Paint" for mspaint.
func namesApp(part, app string) bool {
	p, a := nameKey(part), nameKey(app)
	return p != "" && a != "" && (strings.Contains(a, p) || strings.Contains(p, a))
}

// rowTexts are the texts a row shows, its cells' names and values, the
// element picked in it and the row's own buttons' names aside, at most
// maxRowTexts. What a button shows inside it counts, as a card's title a
// page made a button of ("View details for Sauce Labs Backpack" around
// the words "Sauce Labs Backpack").
func rowTexts(row, picked *Element) []string {
	var out []string
	var visit func(e *Element)
	visit = func(e *Element) {
		for _, c := range e.Children {
			if len(out) == maxRowTexts {
				return
			}
			if c != picked && !buttonRoles[c.Role] { // a row's own buttons' names, the same words in every row
				for _, s := range []string{c.Name, c.Value} {
					s = strings.TrimSpace(s)
					if picked != nil && s == strings.TrimSpace(picked.Name) {
						continue // the pick's own label, such as a radio's "Select"
					}
					if s != "" && !slices.Contains(out, s) && len(out) < maxRowTexts {
						out = append(out, s)
					}
				}
			}
			visit(c)
		}
	}
	visit(row)
	return out
}

// matches counts the elements of window w that target t names: of its
// role and name, within its containers and its row; of those, the ones
// with its id when any has it, as the runner keeps to them. It also says,
// for each of t's row texts, how many rows holding such an element show
// it; nil when t has no row, or its element is gone.
func (d *Driver) matches(ctx context.Context, w Window, t protocol.Target) (int, []int) {
	s := d.look(ctx, w, t, nil)
	return s.n, s.counts
}

// shownInRow is what the row an element whose ancestors are up sits in
// shows, when it sits in each of t's containers and in a row; nil
// otherwise.
func shownInRow(up []*Element, t protocol.Target) []string {
	if !within(up, protocol.Target{In: t.In}) {
		return nil
	}
	for _, a := range slices.Backward(up) {
		if rowRoles[a.Role] {
			return rowTexts(a, nil)
		}
	}
	return nil
}

// within reports whether an element whose ancestors are up sits in each
// of t's containers, in order, and in a row showing each of its row texts.
func within(up []*Element, t protocol.Target) bool {
	k := 0
	for _, a := range up {
		if k < len(t.In) && a.Role == t.In[k].Role && a.Name == t.In[k].Name {
			k++
		}
	}
	if k < len(t.In) {
		return false
	}
	if len(t.Row) == 0 {
		return true
	}
	for _, a := range slices.Backward(up) {
		if rowRoles[a.Role] {
			shown := rowTexts(a, nil)
			return !slices.ContainsFunc(t.Row, func(s string) bool { return !slices.Contains(shown, s) })
		}
	}
	return false
}

// names reports whether target t names element e by its role and name.
func names(t protocol.Target, e *Element) bool {
	return e.Role == t.Role && strings.TrimSpace(e.Name) == strings.TrimSpace(t.Name)
}

// each calls visit with every element under root, root too, and its
// ancestors from root down.
func each(root *Element, visit func(e *Element, up []*Element)) {
	var walk func(e *Element, up []*Element)
	walk = func(e *Element, up []*Element) {
		visit(e, up)
		up = append(up, e)
		for _, c := range e.Children {
			walk(c, up)
		}
	}
	walk(root, nil)
}

// onlyIn is the one element under root that target t names, by its role,
// name, containers and id; nil when it names none, or several and its id
// does not tell them apart.
func onlyIn(root *Element, t protocol.Target) *Element {
	var found []*Element
	each(root, func(e *Element, up []*Element) {
		if names(t, e) && within(up, t) && (t.ID == "" || strings.TrimSpace(e.ID) == t.ID) {
			found = append(found, e)
		}
	})
	if len(found) != 1 {
		return nil
	}
	return found[0]
}

// only reads window w's tree and gives use the one element target t names
// there, while the read is held; false when it names none, or several and
// its id does not tell them apart.
func (d *Driver) only(ctx context.Context, w Window, t protocol.Target, use func(*Element)) bool {
	root, err := d.tree(ctx, w)
	if err != nil {
		return false
	}
	defer d.release(root, nil, nil)
	el := onlyIn(root, t)
	if el != nil {
		use(el)
	}
	return el != nil
}

// valueIn is what the one element of window w that target t names holds,
// read from the window's tree, as only finds it.
func (d *Driver) valueIn(ctx context.Context, w Window, t protocol.Target) (value string, ok bool) {
	ok = d.only(ctx, w, t, func(el *Element) { value = el.Value })
	return value, ok
}

// placeIn is where the one element of window w that target t names is on
// the screen, read from the window's tree, as only finds it.
func (d *Driver) placeIn(ctx context.Context, w Window, t protocol.Target) (place Rect, ok bool) {
	var err error
	ok = d.only(ctx, w, t, func(el *Element) { place, err = d.bounds(ctx, el.Ref) })
	return place, ok && err == nil
}

package pagetree

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strings"
)

// PageData — data passed to the HTML template.
type PageData struct {
	Title         string
	MetaDesc      string
	Robots        string
	Canonical     string
	OgTitle       string
	OgDescription string
	OgImage       string // absolute
	OgType        string
	OgURL         string // absolute
	TwitterCard   string
	JSONLD        template.JS
	AlternateMD   string // URL to raw .md
	Breadcrumbs   []Breadcrumb
	Content       template.HTML // sanitized HTML body
	SiteName      string
	Date          string
	Menu          menuData

	// Theme plumbing (used by layouts/layout-head.html).
	ThemeAssets  string // base URL of theme assets, e.g. "/theme/assets"
	ThemeVersion string // cache-busting version

	// Listing pages (layouts/list.html).
	Items      []ListItem
	IsBlog     bool
	Pagination []PageLink
	PrevURL    string
	NextURL    string
	Page       int
	Pages      int
}

// ListItem — one entry in a listing.
type ListItem struct {
	URL   string
	Title string
	Date  string
}

// PageLink — one numbered pagination link.
type PageLink struct {
	Num     int
	URL     string
	Current bool
}

// Breadcrumb — one item in the breadcrumb trail.
type Breadcrumb struct {
	Name string
	URL  string // empty for current page
}

// renderPage produces full HTML for a page using the active theme layout.
func (e *Engine) renderPage(p *Page) ([]byte, error) {
	rawHTML, err := e.cfg.Renderer.Render(p.Markdown)
	if err != nil {
		return nil, fmt.Errorf("render md: %w", err)
	}
	data := e.buildPageData(p)
	data.Content = template.HTML(sanitizeHTML(string(rawHTML)))
	return e.theme.render(e.layoutFor(p), data)
}

// layoutFor picks the theme layout for a page: explicit sidecar "layout",
// then the generic page layout.
func (e *Engine) layoutFor(p *Page) string {
	if l := p.Meta.Layout; l != "" && validLayoutName(l) && e.theme.hasLayout(l) {
		return "layouts/" + l
	}
	return "layouts/page"
}

// validLayoutName allows [a-z0-9_-] only — blocks path traversal via sidecar.
func validLayoutName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// buildPageData assembles the SEO/breadcrumb/theme fields shared by all layouts.
func (e *Engine) buildPageData(p *Page) PageData {
	meta := p.Meta.SEO
	title := meta.MetaTitle
	if title == "" {
		title = p.Meta.Title
	}
	ogTitle := meta.OgTitle
	if ogTitle == "" {
		ogTitle = title
	}
	ogType := meta.OgType
	if ogType == "" {
		ogType = "website"
	}
	twitterCard := meta.TwitterCard
	if twitterCard == "" {
		twitterCard = "summary_large_image"
	}
	canonical := meta.Canonical
	if canonical == "" {
		canonical = e.cfg.SiteURL + p.URL
	}
	ogImage := meta.OgImage
	if ogImage != "" && strings.HasPrefix(ogImage, "/") {
		ogImage = e.cfg.SiteURL + ogImage
	}
	ogURL := e.cfg.SiteURL + p.URL
	crumbs := e.buildBreadcrumbs(p)
	jsonld := e.buildJSONLD(p, canonical, ogImage, crumbs)

	// Alternate markdown link — только для реальных страниц (у листингов и
	// служебных страниц Path пуст, .md-источника у них нет).
	alternateMD := ""
	if e.cfg.SiteURL != "" && p.Path != "" {
		switch {
		case p.URL == "/":
			alternateMD = e.cfg.SiteURL + "/pages/index.md"
		case strings.HasSuffix(p.URL, "/"):
			alternateMD = e.cfg.SiteURL + p.URL + "index.md"
		default:
			alternateMD = e.cfg.SiteURL + p.URL + ".md"
		}
	}

	return PageData{
		Title:         title,
		MetaDesc:      meta.MetaDescription,
		Robots:        meta.Robots,
		Canonical:     canonical,
		OgTitle:       ogTitle,
		OgDescription: meta.OgDescription,
		OgImage:       ogImage,
		OgType:        ogType,
		OgURL:         ogURL,
		TwitterCard:   twitterCard,
		JSONLD:        template.JS(jsonld),
		AlternateMD:   alternateMD,
		Breadcrumbs:   crumbs,
		ThemeAssets:   e.cfg.BaseURL + "/theme/assets",
		ThemeVersion:  e.theme.version(),
		SiteName:      e.siteName(),
		Date:          p.Meta.Date,
		Menu:          e.cachedMenu(),
	}
}

// siteName returns the configured brand or the SiteURL host.
func (e *Engine) siteName() string {
	if e.cfg.SiteName != "" {
		return e.cfg.SiteName
	}
	u := strings.TrimPrefix(strings.TrimPrefix(e.cfg.SiteURL, "https://"), "http://")
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[:i]
	}
	return u
}

// buildBreadcrumbs generates the trail from URL path.
func (e *Engine) buildBreadcrumbs(p *Page) []Breadcrumb {
	crumbs := []Breadcrumb{{Name: "Главная", URL: "/"}}
	// Home page itself has no trail beyond the root.
	if strings.Trim(p.URL, "/") == "" {
		return []Breadcrumb{{Name: "Главная"}}
	}
	// Reconstruct from path: pages/docs/install → Главная / [Секция] / Заголовок
	urlPath := strings.Trim(p.URL, "/")
	segments := strings.Split(urlPath, "/")
	acc := ""
	for i, seg := range segments {
		acc += "/" + seg
		if i == len(segments)-1 {
			// Last = current page
			name := p.Meta.SEO.BreadcrumbTitle
			if name == "" {
				name = p.Meta.Title
			}
			crumbs = append(crumbs, Breadcrumb{Name: name, URL: ""})
		} else {
			// Section — section.json в каталоге, которому соответствует сегмент
			sec, _ := e.store.ReadSection(strings.TrimPrefix(acc, "/"))
			name := sec.Title
			if name == "" {
				name = seg
			}
			crumbs = append(crumbs, Breadcrumb{Name: name, URL: acc})
		}
	}
	return crumbs
}

// buildJSONLD generates structured data for the page.
func (e *Engine) buildJSONLD(p *Page, canonical, ogImage string, crumbs []Breadcrumb) string {
	schema := map[string]any{
		"@context": "https://schema.org",
		"@type":    "Article",
		"headline": p.Meta.Title,
	}
	if p.Meta.Date != "" {
		schema["datePublished"] = p.Meta.Date
	}
	if p.Meta.Modified != "" {
		schema["dateModified"] = p.Meta.Modified
	}
	if ogImage != "" {
		schema["image"] = ogImage
	}
	if canonical != "" {
		schema["mainEntityOfPage"] = canonical
	}
	// BreadcrumbList
	if len(crumbs) >= 2 {
		items := make([]map[string]any, 0, len(crumbs))
		for i, c := range crumbs {
			item := map[string]any{
				"@type":    "ListItem",
				"position": i + 1,
				"name":     c.Name,
			}
			if c.URL != "" {
				item["item"] = e.cfg.SiteURL + c.URL
			}
			items = append(items, item)
		}
		schema["breadcrumb"] = map[string]any{
			"@type":           "BreadcrumbList",
			"itemListElement": items,
		}
	}
	b, _ := json.Marshal(schema)
	// Harden against </script> breakout: JSON is safe inside <script> if we
	// escape the sequence that would close the element.
	return strings.ReplaceAll(string(b), "</", "<\\/")
}

// sanitizeHTML — allowlist-based HTML sanitizer.
func sanitizeHTML(input string) string {
	// Allowed tags
	allowedTags := map[string]bool{
		"p": true, "br": true, "em": true, "strong": true, "i": true, "b": true,
		"ul": true, "ol": true, "li": true,
		"blockquote": true, "code": true, "pre": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"table": true, "thead": true, "tbody": true, "tr": true, "th": true, "td": true,
		"a": true, "img": true, "hr": true, "span": true, "div": true,
		"figure": true, "figcaption": true,
	}
	// Allowed attributes per tag
	allowedAttrs := map[string]map[string]bool{
		"a":   {"href": true, "title": true},
		"img": {"src": true, "width": true, "height": true, "alt": true, "align": true},
	}
	// Allowed URL schemes
	allowedSchemes := map[string]bool{
		"https": true, "http": true, "/": true, "mailto": true,
	}

	var out strings.Builder
	i := 0
	for i < len(input) {
		if input[i] == '<' {
			// Find closing '>' respecting quoted attributes
			end := findTagEnd(input, i)
			if end < 0 {
				break
			}
			tag := input[i : end+1]
			cleaned := cleanTag(tag, allowedTags, allowedAttrs, allowedSchemes)
			out.WriteString(cleaned)
			i = end + 1
			// If disallowed container tag, skip to its closing tag
			tagName := extractTagName(tag)
			if !allowedTags[tagName] && !strings.HasPrefix(tag, "</") && !strings.HasSuffix(tag, "/>") {
				closeTag := "</" + tagName + ">"
				idx := strings.Index(strings.ToLower(input[i:]), strings.ToLower(closeTag))
				if idx >= 0 {
					i += idx + len(closeTag)
				}
			}
		} else {
			out.WriteByte(input[i])
			i++
		}
	}
	return out.String()
}

// findTagEnd finds the index of '>' that closes the tag starting at 'start',
// respecting quoted attribute values that may contain '<' or '>'.
func findTagEnd(input string, start int) int {
	inQuote := byte(0)
	for i := start + 1; i < len(input); i++ {
		c := input[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

// extractTagName returns the lowercase tag name from a tag string.
func extractTagName(tag string) string {
	tag = strings.TrimPrefix(tag, "<")
	tag = strings.TrimPrefix(tag, "/")
	space := strings.IndexAny(tag, " \t\n/>")
	if space < 0 {
		return strings.ToLower(strings.TrimSuffix(tag, ">"))
	}
	return strings.ToLower(tag[:space])
}

// cleanTag validates and cleans a single HTML tag.
func cleanTag(tag string, allowedTags map[string]bool, allowedAttrs map[string]map[string]bool, allowedSchemes map[string]bool) string {
	// Skip closing tags
	if strings.HasPrefix(tag, "</") {
		name := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(tag, "</"), ">"))
		if allowedTags[name] {
			return "</" + name + ">"
		}
		return ""
	}
	// Self-closing or opening tag
	inner := strings.TrimSuffix(strings.TrimPrefix(tag, "<"), ">")
	inner = strings.TrimSuffix(inner, "/")

	// Extract tag name
	space := strings.IndexAny(inner, " \t\n")
	if space < 0 {
		name := strings.ToLower(inner)
		if allowedTags[name] {
			return "<" + name + ">"
		}
		return ""
	}
	name := strings.ToLower(inner[:space])
	if !allowedTags[name] {
		return ""
	}

	// Parse attributes
	attrs := parseAttrs(inner[space:])
	var out strings.Builder
	out.WriteString("<" + name)
	allowed := allowedAttrs[name]
	for k, v := range attrs {
		if allowed == nil || !allowed[k] {
			continue
		}
		// Scheme check for src/href
		if k == "src" || k == "href" {
			if !isAllowedURL(v, allowedSchemes) {
				continue
			}
		}
		// Strip on* handlers (already filtered by allowlist but belt-and-suspenders)
		if strings.HasPrefix(strings.ToLower(k), "on") {
			continue
		}
		out.WriteString(" " + k + `="` + escapeAttr(v) + `"`)
	}
	if strings.HasSuffix(tag, "/>") {
		out.WriteString("/>")
	} else {
		out.WriteString(">")
	}
	return out.String()
}

// parseAttrs extracts key="value" pairs from an attribute string.
func parseAttrs(s string) map[string]string {
	attrs := make(map[string]string)
	s = strings.TrimSpace(s)
	for s != "" {
		s = strings.TrimLeft(s, " \t\n")
		if s == "" {
			break
		}
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			// Boolean attribute
			name := strings.ToLower(strings.Fields(s)[0])
			attrs[name] = ""
			s = ""
			continue
		}
		name := strings.ToLower(strings.TrimSpace(s[:eq]))
		rest := strings.TrimLeft(s[eq+1:], " \t\n")
		var val string
		if len(rest) > 0 && (rest[0] == '"' || rest[0] == '\'') {
			q := rest[0]
			end := strings.IndexByte(rest[1:], q)
			if end < 0 {
				break
			}
			val = rest[1 : 1+end]
			s = rest[end+2:]
		} else {
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				break
			}
			val = fields[0]
			s = strings.TrimPrefix(rest, val)
		}
		attrs[name] = val
	}
	return attrs
}

// isAllowedURL checks scheme allowlist.
func isAllowedURL(u string, allowed map[string]bool) bool {
	u = strings.TrimSpace(u)
	if u == "" {
		return false
	}
	if strings.HasPrefix(u, "//") {
		return false // protocol-relative
	}
	if strings.HasPrefix(u, "/") {
		return true // root-relative
	}
	if strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "javascript:") || strings.HasPrefix(u, "vbscript:") {
		return false
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	if parsed.Scheme == "" {
		return true // relative path
	}
	return allowed[parsed.Scheme]
}

// escapeAttr escapes attribute values.
func escapeAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}
